// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package mem

// PoWChallengeStore gatekeeps an endpoint behind a proof-of-work challenge
// instead of a session/cookie. The flow is:
//
//  1. Client calls IssueHandler(), gets back a random token + difficulty.
//  2. Client brute-forces a nonce such that
//     sha512(token + ":" + nonce), hex-encoded, has `difficulty` leading
//     '0' characters.
//  3. Client calls a protected endpoint with X-PoW-Token / X-PoW-Nonce
//     headers set. VerifyAndConsume(c, stage) verifies the solution and
//     marks that specific stage consumed — a token is not deleted until
//     ALL of its stages have been consumed.
//
// A single solved token now covers exactly two calls — one per
// PoWStage — instead of being single-use overall. This means a normal
// login only needs one PoW solve (fetch the public key, then
// authenticate), while an attacker still can't spend a solve twice on
// the SAME stage (e.g. two authenticate attempts off one solve).
//
// There is still no session in the traditional sense: nothing is issued
// to the client beyond the response bodies, and once both stages of a
// token are consumed it's gone — the next login needs a brand new
// challenge from step 1.
//
// Usage:
//
//	pow := mem.NewPoWChallengeStore(5) // 5 leading hex-zero chars
//
//	app.Get("/api/challenge", pow.IssueHandler())
//	app.Get("/api/public-key", pow.RequireSolved(mem.PoWStagePublicKey), api.GetPublicKey)
//	app.Post("/api/authenticate", pow.RequireSolved(mem.PoWStageAuthenticate), api.Authenticate)

import (
    "crypto/rand"
    "crypto/sha512"
    "encoding/hex"
    "time"

    "github.com/gofiber/fiber/v3"
)

// powChallengeTTL is intentionally a fixed constant, not a constructor
// parameter — challenges expire in exactly 2 minutes, full stop.
const powChallengeTTL = 2 * time.Minute

const powChallengeSweepInterval = 1 * time.Minute

const (
    powChallengeTokenHeader = "X-PoW-Token"
    powChallengeNonceHeader = "X-PoW-Nonce"
    powChallengeMaxNonceLen = 128 // guards against absurdly large nonce strings
)

// PoWStage identifies which protected call a token's solve is being spent
// on. A token can be consumed for each stage exactly once.
type PoWStage int

const (
    PoWStagePublicKey PoWStage = iota
    PoWStageAuthenticate
)

// powChallengeState is what's actually stored per token. difficulty is
// captured at issue time (not read from s.difficulty at verify time) so
// changing difficulty for future challenges never invalidates ones already
// outstanding. The two bools are what make a token two-use instead of
// single-use: each stage can only ever flip false -> true once.
type powChallengeState struct {
    difficulty        int
    publicKeyConsumed bool
    authConsumed      bool
}

// PoWChallengeStore issues and verifies proof-of-work challenges. Safe for
// concurrent use.
type PoWChallengeStore struct {
    challenges *TTLStore[string, powChallengeState]
    difficulty int
}

// NewPoWChallengeStore creates a store that issues challenges at the given
// difficulty
func NewPoWChallengeStore(difficulty int) *PoWChallengeStore {
    return &PoWChallengeStore{
        challenges: NewTTLStore[string, powChallengeState](powChallengeTTL, powChallengeSweepInterval, nil),
        difficulty: difficulty,
    }
}

func generatePoWToken() (string, error) {
    var buf = make([]byte, 64)
    if _, err := rand.Read(buf); err != nil {
        return "", err
    }
    return hex.EncodeToString(buf), nil
}

// solvesPoWChallenge reports whether nonce is a valid solution for token at
// the given difficulty: sha512(token + ":" + nonce), hex-encoded, must
// start with `difficulty` '0' characters.
func solvesPoWChallenge(token, nonce string, difficulty int) bool {
    var sum = sha512.Sum512([]byte(token + ":" + nonce))
    var hexSum = hex.EncodeToString(sum[:])
    if difficulty > len(hexSum) {
        return false
    }
    for i := 0; i < difficulty; i++ {
        if hexSum[i] != '0' {
            return false
        }
    }
    return true
}

// powChallengeResponse is the JSON body returned by IssueHandler.
type powChallengeResponse struct {
    Token      string `json:"token"`
    Difficulty int    `json:"difficulty"`
    ExpiresMS  int64  `json:"expires_in_ms"`
    Algorithm  string `json:"algorithm"`
}

// IssueHandler generates a new challenge, stores it with a strict
// 2-minute expiry, and returns it to the client. Both stages start
// unconsumed.
func (s *PoWChallengeStore) IssueHandler() fiber.Handler {
    return func(c fiber.Ctx) error {
        var token, err = generatePoWToken()
        if err != nil {
            return fiber.NewError(fiber.StatusInternalServerError, "failed to generate challenge")
        }

        s.challenges.SetTTL(token, powChallengeState{difficulty: s.difficulty})

        return c.JSON(powChallengeResponse{
            Token:      token,
            Difficulty: s.difficulty,
            ExpiresMS:  powChallengeTTL.Milliseconds(),
            Algorithm:  `sha512(token + ":" + nonce), hex-encoded, must start with "difficulty" zero chars`,
        })
    }
}

// VerifyAndConsume checks the X-PoW-Token / X-PoW-Nonce headers on c
// against a stored challenge and, if valid, marks the given stage
// consumed. Returns the verified token on success (callers that
// need to bind something else — e.g. a decrypted payload — to this exact
// challenge use it for that; RequireSolved discards it) and "" + error
// otherwise.
//
// A stage that's already been consumed on this token is rejected even if
// the other stage still has its use available — this is what stops an
// attacker from spending both uses on the SAME stage (e.g. two
// authenticate attempts off one solve). The token itself is only deleted
// once BOTH stages have been consumed; until then it's re-stored with its
// original expiry untouched (see SetKeepExpiry in store.go) so partially
// using a token can't extend its 2-minute lifetime.
func (s *PoWChallengeStore) VerifyAndConsume(c fiber.Ctx, stage PoWStage) (string, error) {
    var token = string([]byte(c.Get(powChallengeTokenHeader)))
    var nonce = string([]byte(c.Get(powChallengeNonceHeader)))

    if len(token) == 0 || len(nonce) == 0 {
        return "", fiber.NewError(fiber.StatusUnauthorized, "missing proof-of-work token/nonce")
    }
    if len(nonce) > powChallengeMaxNonceLen {
        return "", fiber.NewError(fiber.StatusBadRequest, "nonce too long")
    }

    var state, ok = s.challenges.GetTTL(token)
    if !ok {
        return "", fiber.NewError(fiber.StatusUnauthorized, "challenge not found or expired")
    }

    switch stage {
    case PoWStagePublicKey:
        if state.publicKeyConsumed {
            return "", fiber.NewError(fiber.StatusUnauthorized, "challenge already used for this stage")
        }
    case PoWStageAuthenticate:
        if state.authConsumed {
            return "", fiber.NewError(fiber.StatusUnauthorized, "challenge already used for this stage")
        }
    default:
        return "", fiber.NewError(fiber.StatusInternalServerError, "unknown proof-of-work stage")
    }

    if !solvesPoWChallenge(token, nonce, state.difficulty) {
        return "", fiber.NewError(fiber.StatusUnauthorized, "invalid proof-of-work solution")
    }

    switch stage {
    case PoWStagePublicKey:
        state.publicKeyConsumed = true
    case PoWStageAuthenticate:
        state.authConsumed = true
    }

    if state.publicKeyConsumed && state.authConsumed {
        s.challenges.Delete(token)
    } else {
        s.challenges.SetKeepExpiry(token, state)
    }

    return token, nil
}

// RequireSolved is a thin middleware wrapper around VerifyAndConsume, for
// routes happy to rely on correct wiring at the router level. stage
// identifies which of the token's two uses this route consumes.
func (s *PoWChallengeStore) RequireSolved(stage PoWStage) fiber.Handler {
    return func(c fiber.Ctx) error {
        if _, err := s.VerifyAndConsume(c, stage); err != nil {
            return err
        }
        return c.Next()
    }
}

