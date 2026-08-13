package types

import "time"

type AdminCredential struct {
    ID             int
    PrivateKeyPath string
    HashedPassword string
    Email          string
    ServerEmail    string
    CreatedAt      time.Time
}

