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
//  3. Client calls the protected endpoint with X-PoW-Token / X-PoW-Nonce
//     headers set. RequireSolved() verifies the solution, deletes the
//     token from the store immediately (so it can never be reused), and
//     only then lets the real handler run.
//
// There is no session: nothing is issued to the client on success besides
// the response body, and the token from step 2 is single-use — the next
// request to the same endpoint needs a brand new challenge from step 1.
//
// Usage:
//
//	pow := mem.NewPoWChallengeStore(5) // 5 leading hex-zero chars
//
//	app.Get("/api/challenge", pow.IssueHandler())
//	app.Get("/api/secret", pow.RequireSolved(), mem.SecretHandler())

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

// PoWChallengeStore issues and verifies proof-of-work challenges. Safe for
// concurrent use.
type PoWChallengeStore struct {
    // challenges maps token -> the difficulty it was issued at. Storing
    // difficulty per-entry (rather than only reading s.difficulty at
    // verify time) means changing s.difficulty for future challenges never
    // invalidates challenges already outstanding.
    challenges *TTLStore[string, int]
    difficulty int
}

// NewPoWChallengeStore creates a store that issues challenges at the given
// difficulty
func NewPoWChallengeStore(difficulty int) *PoWChallengeStore {
    return &PoWChallengeStore{
        challenges: NewTTLStore[string, int](powChallengeTTL, powChallengeSweepInterval, nil),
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
// 2-minute expiry, and returns it to the client.
func (s *PoWChallengeStore) IssueHandler() fiber.Handler {
    return func(c fiber.Ctx) error {
        var token, err = generatePoWToken()
        if err != nil {
            return fiber.NewError(fiber.StatusInternalServerError, "failed to generate challenge")
        }

        s.challenges.SetTTL(token, s.difficulty)

        return c.JSON(powChallengeResponse{
            Token:      token,
            Difficulty: s.difficulty,
            ExpiresMS:  powChallengeTTL.Milliseconds(),
            Algorithm:  `sha512(token + ":" + nonce), hex-encoded, must start with "difficulty" zero chars`,
        })
    }
}

// VerifyAndConsume checks the X-PoW-Token / X-PoW-Nonce headers on c against
// a stored challenge and, if valid, deletes the challenge immediately so it
// can never be verified again. Returns nil on success, a *fiber.Error
// otherwise.
func (s *PoWChallengeStore) VerifyAndConsume(c fiber.Ctx) error {
    var token = c.Get(powChallengeTokenHeader)
    var nonce = c.Get(powChallengeNonceHeader)

    if len(token) == 0 || len(nonce) == 0 {
        return fiber.NewError(fiber.StatusUnauthorized, "missing proof-of-work token/nonce")
    }
    if len(nonce) > powChallengeMaxNonceLen {
        return fiber.NewError(fiber.StatusBadRequest, "nonce too long")
    }

    var difficulty, ok = s.challenges.GetTTL(token)
    if !ok {
        return fiber.NewError(fiber.StatusUnauthorized, "challenge not found or expired")
    }

    if !solvesPoWChallenge(token, nonce, difficulty) {
        return fiber.NewError(fiber.StatusUnauthorized, "invalid proof-of-work solution")
    }

    s.challenges.Delete(token)
    return nil
}

// RequireSolved is a thin middleware wrapper around VerifyAndConsume, for
// routes happy to rely on correct wiring at the router level.
func (s *PoWChallengeStore) RequireSolved() fiber.Handler {
    return func(c fiber.Ctx) error {
        if err := s.VerifyAndConsume(c); err != nil {
            return err
        }
        return c.Next()
    }
}

