package api

import (
    "bytes"
    "crypto/rand"
    "crypto/rsa"
    "crypto/sha512"
    "crypto/x509"
    "database/sql"
    "encoding/base64"
    "encoding/pem"
    "fmt"
    "net/http"
    "os"
    "path/filepath"
    "time"

    "git.jelius.dev/jelius-sama/Portfolio/db"
    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "git.jelius.dev/jelius-sama/Portfolio/types"
    "github.com/gofiber/fiber/v3"
    "github.com/google/uuid"
    "github.com/jelius-sama/logger"
)

func GetAdminCredential() (*types.AdminCredential, error) {
    query := `
    SELECT id, private_key_path, public_key_path, hashed_password, email, work_email, server_email, created_at
    FROM administration
    ORDER BY created_at DESC
    LIMIT 1;
    `

    var admin types.AdminCredential

    if err := db.DB.QueryRow(query).Scan(
        &admin.ID,
        &admin.PrivateKeyPath,
        &admin.PublicKeyPath,
        &admin.HashedPassword,
        &admin.Email,
        &admin.WorkEmail,
        &admin.ServerEmail,
        &admin.CreatedAt,
    ); err != nil {
        if err == sql.ErrNoRows {
            logger.Panic("invalid server configuration, no admin credentials in database")
            return nil, nil
        }
        return nil, err
    }

    return &admin, nil
}

func loadPrivateKey(path string) (*rsa.PrivateKey, error) {
    path = filepath.Join(types.EVDataDir.Get().Value, path)

    var raw, err = os.ReadFile(path)
    if err != nil {
        return nil, err
    }

    block, _ := pem.Decode(raw)
    if block == nil {
        return nil, fmt.Errorf("no PEM block found in %q", path)
    }

    if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
        return key, nil
    }

    parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
    if err != nil {
        return nil, fmt.Errorf("parse private key %q: unrecognized format: %w", path, err)
    }
    key, ok := parsed.(*rsa.PrivateKey)
    if !ok {
        return nil, fmt.Errorf("parse private key %q: not an RSA key (got %T)", path, parsed)
    }
    return key, nil
}

func AuthenticateAdmin(c fiber.Ctx) error {
    if k := c.Cookies("auth_token"); len(k) != 0 {
        var expiresAt, ok = mem.AdminSession.Get(k)
        if ok && !time.Now().After(expiresAt) {
            mem.AdminSession.Destroy(k)
            return c.Status(fiber.StatusBadRequest).JSON(types.ErrorResp{
                Code:    fiber.StatusBadRequest,
                Message: "Bad Request",
            })
        }
    }

    var email string = c.FormValue("email")
    var password string = c.FormValue("password")

    // Generic error to use used throughout, see server logs for real error messages
    var errUnthorized types.ErrorResp = types.ErrorResp{
        Code:    fiber.StatusUnauthorized,
        Message: "Attempted unauthorized access will have bad consequences. You have been warned!",
    }

    if len(email) == 0 || len(password) == 0 {
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    var adminCred, adminCredErr = GetAdminCredential()
    if adminCredErr != nil {
        logger.Error(adminCredErr)
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    if email != adminCred.Email {
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Decode the Base64 ciphertext back into raw bytes
    var cipherText, decodeErr = base64.StdEncoding.DecodeString(password)
    if decodeErr != nil {
        logger.Error(decodeErr)
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    var privateKey, loadErr = loadPrivateKey(adminCred.PrivateKeyPath)
    if loadErr != nil {
        logger.Error(loadErr)
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Decrypt the password using the standard RSA-OAEP method OAEP
    // with SHA-512 is the secure, modern practice for RSA encryption
    var plainText, decryptErr = rsa.DecryptOAEP(sha512.New(), rand.Reader, privateKey, cipherText, nil)
    if decryptErr != nil {
        logger.Error(decryptErr)
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // One-way hash the plaintext password using SHA-512
    var hasher = sha512.New()
    hasher.Write(plainText)
    var hashedPassword = hasher.Sum(nil)
    var hashedAdminPass = []byte(adminCred.HashedPassword)

    // Compare against the hardcoded hash
    if bytes.Equal(hashedAdminPass, hashedPassword) {
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    var token, err = uuid.NewUUID()
    if err != nil {
        logger.Error(c.Path(), err.Error())
        return c.Status(http.StatusInternalServerError).JSON(types.ErrorResp{
            Code:    fiber.StatusInternalServerError,
            Message: "Internal Server Error",
        })
    }

    c.Cookie(&fiber.Cookie{
        Name:     "auth_token",
        Value:    token.String(),
        Expires:  time.Now().Add(6 * time.Hour),
        HTTPOnly: true,
        Secure:   true,
        SameSite: "Strict",
    })

    mem.AdminSession.Create(token.String())

    return c.SendStatus(fiber.StatusNoContent)
}

