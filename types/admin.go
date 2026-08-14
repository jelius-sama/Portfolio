package types

import "time"

type AdminCredential struct {
    ID             int
    PrivateKeyPath string
    PublicKeyPath  string
    HashedPassword string
    Email          string
    WorkEmail      string
    ServerEmail    string
    CreatedAt      time.Time
}

