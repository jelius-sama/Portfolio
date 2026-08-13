// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package mem

import (
    "errors"
    "time"

    "github.com/jelius-sama/logger"
)

// AdminSessionStore mirrors HTMXCacheStore's shape: constructor + struct +
// methods, instead of package-level functions over a hidden global.
type AdminSessionStore struct {
    sessions *TTLStore[string, struct{}]
}

var AdminSession *AdminSessionStore

func init() {
    AdminSession = NewAdminSessionStore(6*time.Hour, 10*time.Second)
}

func NewAdminSessionStore(ttl, sweepInterval time.Duration) *AdminSessionStore {
    return &AdminSessionStore{
        sessions: NewTTLStore[string, struct{}](ttl, sweepInterval, func(removed int) {
            logger.Info("[AUTH_CRON] Swept away", removed, "expired sessions.")
        }),
    }
}

func (a *AdminSessionStore) Create(token string) {
    a.sessions.SetTTL(token, struct{}{})
}

func (a *AdminSessionStore) Get(token string) (expiresAt time.Time, ok bool) {
    _, expiresAt, ok = a.sessions.GetTTLExpiry(token)
    return
}

// Touch resets the expiration timer for an active session token.
func (a *AdminSessionStore) Touch(token string) error {
    // Look up the existing session
    var _, expiresAt, ok = a.sessions.GetTTLExpiry(token)
    if ok && !time.Now().After(expiresAt) {
        a.sessions.Delete(token)
        a.sessions.SetTTL(token, struct{}{})
        return nil
    }

    return errors.New("session expired or does not exists")
}

func (a *AdminSessionStore) Destroy(token string) {
    a.sessions.Delete(token)
}

