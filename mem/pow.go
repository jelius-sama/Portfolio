// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package mem

import (
    "crypto/rand"
    "crypto/sha512"
    "encoding/hex"
    "fmt"
    "time"

    "github.com/gofiber/fiber/v3"
    "github.com/jelius-sama/logger"
)

const powChallengeTTL = 2 * time.Minute
const powChallengeSweepInterval = 1 * time.Minute

const (
    powChallengeTokenHeader = "X-PoW-Token"
    powChallengeNonceHeader = "X-PoW-Nonce"
    powChallengeMaxNonceLen = 128
)

type PoWStage int

const (
    PoWStagePublicKey PoWStage = iota
    PoWStageAuthenticate
)

type powChallengeState struct {
    difficulty        int
    publicKeyConsumed bool
    authConsumed      bool
}

type PoWChallengeStore struct {
    challenges *TTLStore[string, powChallengeState]
    difficulty int
}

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

type powChallengeResponse struct {
    Token      string `json:"token"`
    Difficulty int    `json:"difficulty"`
    ExpiresMS  int64  `json:"expires_in_ms"`
    Algorithm  string `json:"algorithm"`
}

func (s *PoWChallengeStore) IssueHandler() fiber.Handler {
    return func(c fiber.Ctx) error {
        var token, err = generatePoWToken()
        if err != nil {
            return fiber.NewError(fiber.StatusInternalServerError, "failed to generate challenge")
        }

        logger.Info(fmt.Sprintf("[pow.IssueHandler] Issuing token=%q", token))
        s.challenges.SetTTL(token, powChallengeState{difficulty: s.difficulty})

        return c.JSON(powChallengeResponse{
            Token:      token,
            Difficulty: s.difficulty,
            ExpiresMS:  powChallengeTTL.Milliseconds(),
            Algorithm:  `sha512(token + ":" + nonce), hex-encoded, must start with "difficulty" zero chars`,
        })
    }
}

func (s *PoWChallengeStore) VerifyAndConsume(c fiber.Ctx, stage PoWStage) (string, error) {
    var token = c.Get(powChallengeTokenHeader)
    var nonce = c.Get(powChallengeNonceHeader)

    logger.Info(fmt.Sprintf("[pow.VerifyAndConsume] Initiated Stage=%d | token=%q (len=%d) | nonce=%q (len=%d)", stage, token, len(token), nonce, len(nonce)))

    if len(token) == 0 || len(nonce) == 0 {
        return "", fiber.NewError(fiber.StatusUnauthorized, "missing proof-of-work token/nonce")
    }
    if len(nonce) > powChallengeMaxNonceLen {
        return "", fiber.NewError(fiber.StatusBadRequest, "nonce too long")
    }

    var state, ok = s.challenges.GetTTL(token)
    if !ok {
        logger.Info(fmt.Sprintf("[pow.VerifyAndConsume] FAILED: GetTTL returned false for token=%q", token))
        return "", fiber.NewError(fiber.StatusUnauthorized, "challenge not found or expired")
    }

    logger.Info(fmt.Sprintf("[pow.VerifyAndConsume] State loaded: pubKey=%v, auth=%v", state.publicKeyConsumed, state.authConsumed))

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
        logger.Info("[pow.VerifyAndConsume] FAILED: Invalid PoW solution")
        return "", fiber.NewError(fiber.StatusUnauthorized, "invalid proof-of-work solution")
    }

    switch stage {
    case PoWStagePublicKey:
        state.publicKeyConsumed = true
    case PoWStageAuthenticate:
        state.authConsumed = true
    }

    if state.publicKeyConsumed && state.authConsumed {
        logger.Info(fmt.Sprintf("[pow.VerifyAndConsume] Both stages consumed. Deleting token=%q", token))
        s.challenges.Delete(token)
    } else {
        logger.Info(fmt.Sprintf("[pow.VerifyAndConsume] Stage %d consumed. Saving updated state.", stage))
        s.challenges.SetKeepExpiry(token, state)
    }

    return token, nil
}

func (s *PoWChallengeStore) RequireSolved(stage PoWStage) fiber.Handler {
    return func(c fiber.Ctx) error {
        if _, err := s.VerifyAndConsume(c, stage); err != nil {
            return err
        }
        return c.Next()
    }
}

