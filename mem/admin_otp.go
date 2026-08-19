// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package mem

// AdminLoginOTP backs the auth/stage-3 email-code OTP step: password
// verification succeeds -> a 6-digit code is emailed and a pending token
// is created here -> the client submits both back to /api/verify-otp.
//
// Records expire in adminLoginOTPTTL regardless of use, and are deleted
// outright the moment they're spent, either by a correct guess or by
// hitting adminLoginOTPMaxAttempts on wrong ones — either way the caller
// treats "not found" the same as "expired": restart from /api/challenge.

import (
    "crypto/rand"
    "crypto/subtle"
    "encoding/hex"
    "fmt"
    "math/big"
    "time"
)

const (
    adminLoginOTPTTL           = 2 * time.Minute
    adminLoginOTPSweepInterval = 1 * time.Minute
    adminLoginOTPMaxAttempts   = 5
)

type adminLoginOTPRecord struct {
    code     string
    attempts int
}

var adminLoginOTPStore = NewTTLStore[string, adminLoginOTPRecord](adminLoginOTPTTL, adminLoginOTPSweepInterval, nil)

// GenerateOTPCode returns a random 6-digit code, zero-padded. crypto/rand,
// not math/rand — this is a short-lived credential even though it's
// delivered over email rather than typed by the user.
func GenerateOTPCode() (string, error) {
    n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
    if err != nil {
        return "", err
    }
    return fmt.Sprintf("%06d", n.Int64()), nil
}

// GenerateOTPPendingToken returns a random hex token, same shape as the
// PoW token generator — this is deliberately also suitable to become the
// eventual session token on success (see Verify's doc comment).
func GenerateOTPPendingToken() (string, error) {
    buf := make([]byte, 32)
    if _, err := rand.Read(buf); err != nil {
        return "", err
    }
    return hex.EncodeToString(buf), nil
}

// AdminLoginOTP namespaces these under a struct-value call site
// (mem.AdminLoginOTP.Create(...) etc.), matching the existing
// mem.AdminSession convention rather than package-level functions.
var AdminLoginOTP adminLoginOTP

type adminLoginOTP struct{}

// Create stores code under pendingToken with a fresh 2-minute expiry and
// zero attempts.
func (adminLoginOTP) Create(pendingToken, code string) {
    adminLoginOTPStore.SetTTL(pendingToken, adminLoginOTPRecord{code: code})
}

// Verify looks up pendingToken and compares submittedCode against the
// stored code. Three distinct outcomes, all of which the caller needs to
// handle differently:
//
//   - found=false: token doesn't exist or already expired/was spent.
//     Nothing to increment — caller should treat the whole OTP stage as
//     invalid and send the client back to /api/challenge.
//   - found=true, correct=false: token still valid, code was wrong.
//     attemptsExhausted reports whether THIS failure was the one that hit
//     adminLoginOTPMaxAttempts — if true, the record has already been
//     deleted as part of this call, so the caller should treat it exactly
//     like found=false from here on. If false, the record survives with
//     its attempt count bumped (expiry untouched) and the client can
//     retry the form.
//   - found=true, correct=true: the record has already been deleted
//     as part of this call — single successful use, same as
//     PoWChallengeStore.
func (adminLoginOTP) Verify(pendingToken, submittedCode string) (found, correct, attemptsExhausted bool) {
    rec, ok := adminLoginOTPStore.GetTTL(pendingToken)
    if !ok {
        return false, false, false
    }

    if subtle.ConstantTimeCompare([]byte(rec.code), []byte(submittedCode)) == 1 {
        adminLoginOTPStore.Delete(pendingToken)
        return true, true, false
    }

    rec.attempts++
    if rec.attempts >= adminLoginOTPMaxAttempts {
        adminLoginOTPStore.Delete(pendingToken)
        return true, false, true
    }

    adminLoginOTPStore.SetKeepExpiry(pendingToken, rec)
    return true, false, false
}

// Destroy removes a pending record outright, without going through
// Verify — for deliberately abandoning a flow (e.g. re-issuing a fresh
// code before the old one expires).
func (adminLoginOTP) Destroy(pendingToken string) {
    adminLoginOTPStore.Delete(pendingToken)
}

