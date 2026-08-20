package api

import (
    "crypto/rand"
    "crypto/rsa"
    "crypto/sha512"
    "crypto/subtle"
    "crypto/x509"
    "database/sql"
    "encoding/base64"
    "encoding/hex"
    "encoding/pem"
    "fmt"
    "net/http"
    "os"
    "path/filepath"
    "strings"
    "time"

    "git.jelius.dev/jelius-sama/Portfolio/db"
    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "git.jelius.dev/jelius-sama/Portfolio/renderer"
    "git.jelius.dev/jelius-sama/Portfolio/template/components"
    "git.jelius.dev/jelius-sama/Portfolio/template/pages"
    "git.jelius.dev/jelius-sama/Portfolio/types"
    "github.com/gofiber/fiber/v3"
    libmailer "github.com/jelius-sama/libmailer/api"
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

            logger.Warning("Attempted admin access denied\n\tReason:", "repeatitive access requested")
            return c.Status(fiber.StatusBadRequest).JSON(types.ErrorResp{
                Code:    fiber.StatusBadRequest,
                Message: "Bad Request",
            })
        }
    }

    // Generic error used throughout, see server logs for real error messages
    var errUnthorized types.ErrorResp = types.ErrorResp{
        Code:    fiber.StatusUnauthorized,
        Message: "Attempted unauthorized access will have bad consequences. You have been warned!",
    }

    // PoW gate. Consumes this token's authenticate stage — if it was
    // already used for authenticate (or never solved, or expired), this
    // fails before anything else runs. VerifyAndConsume hands back the
    // token itself, which step 2 needs to bind against the ciphertext.
    // FIXME: This fails in prod but works perfectly fine in dev mode, this is so fucked up
    var powToken, powErr = GetPowCtx().VerifyAndConsume(c, mem.PoWStageAuthenticate)
    if powErr != nil {
        logger.Warning("Attempted admin access denied\n\tReason:", powErr.Error())
        return c.Status(fiber.StatusUnauthorized).JSON(errUnthorized)
    }

    var email string = c.FormValue("email")
    var password string = c.FormValue("password")

    if len(email) == 0 || len(password) == 0 {
        logger.Warning("Attempted admin access denied\n\tReason:", "email or password was empty")
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    var adminCred, adminCredErr = GetAdminCredential()
    if adminCredErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", adminCredErr.Error())
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    if email != adminCred.Email {
        logger.Warning("Attempted admin access denied\n\tReason:", "mismatched admin email")
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Decode the Base64 ciphertext back into raw bytes
    var cipherText, decodeErr = base64.StdEncoding.DecodeString(password)
    if decodeErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", decodeErr.Error())
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    var privateKey, loadErr = loadPrivateKey(adminCred.PrivateKeyPath)
    if loadErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", loadErr.Error())
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Decrypt the password using the standard RSA-OAEP method OAEP
    // with SHA-512 is the secure, modern practice for RSA encryption
    var plainText, decryptErr = rsa.DecryptOAEP(sha512.New(), rand.Reader, privateKey, cipherText, nil)
    if decryptErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", decryptErr.Error())
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // The plaintext is "fingerprint:password", where fingerprint is
    // the first 16 bytes of sha512(token), hex-encoded — not the raw
    // token. The client does this purely to shrink the RSA-OAEP payload
    // (OAEP's max message length shrinks with key size + hash size, and a
    // 128-char raw token was pushing that limit); it doesn't change what's
    // actually being verified. Recompute the same fingerprint from
    // powToken and compare — this is still exactly the same binding
    // check, just against a shorter derived value instead of the token
    // itself.
    var fingerprintSum = sha512.Sum512([]byte(powToken))
    var tokenFingerprint = hex.EncodeToString(fingerprintSum[:16])

    var parts = strings.SplitN(string(plainText), ":", 2)
    if len(parts) != 2 || parts[0] != tokenFingerprint {
        logger.Warning("Attempted admin access denied\n\tReason:", "invalid PoW token")
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Reassign plainText to just the password half — everything below
    // this line is unchanged from before.
    plainText = []byte(parts[1])

    // One-way hash the plaintext password using SHA-512
    var hasher = sha512.New()
    hasher.Write(plainText)
    var hashedPassword = hasher.Sum(nil)
    var hashedAdminPass, hexErr = hex.DecodeString(adminCred.HashedPassword)
    if hexErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", hexErr.Error())
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Compare against the hardcoded hash. subtle.ConstantTimeCompare
    // instead of bytes.Equal — a byte-by-byte compare returns early on the
    // first mismatch, which leaks how many leading bytes matched via
    // response timing. Doesn't matter much against a 64-byte SHA-512
    // digest in practice, but it's the correct primitive for comparing
    // secret-derived values and costs nothing here.
    if subtle.ConstantTimeCompare(hashedAdminPass, hashedPassword) != 1 {
        logger.Warning("Attempted admin access denied\n\tReason:", "invalid password")
        return c.Status(http.StatusUnauthorized).JSON(errUnthorized)
    }

    // Password verified. Do NOT set auth_token / create a session yet —
    // OTP is mandatory before the session goes live.
    var code, codeErr = mem.GenerateOTPCode()
    if codeErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", codeErr.Error())
        return c.Status(http.StatusInternalServerError).JSON(types.ErrorResp{
            Code:    fiber.StatusInternalServerError,
            Message: "Internal Server Error",
        })
    }

    var pendingToken, tokenErr = mem.GenerateOTPPendingToken()
    if tokenErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", tokenErr.Error())
        return c.Status(http.StatusInternalServerError).JSON(types.ErrorResp{
            Code:    fiber.StatusInternalServerError,
            Message: "Internal Server Error",
        })
    }

    mem.AdminLoginOTP.Create(pendingToken, code)

    var mailHtml, htmlBuildErr = buildEmailHTML(c, &code)
    if htmlBuildErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", htmlBuildErr.Error())
        // Don't leave a valid, guessable code sitting in the store for an
        // email that never actually went out.
        mem.AdminLoginOTP.Destroy(pendingToken)
        return c.Status(http.StatusInternalServerError).JSON(types.ErrorResp{
            Code:    fiber.StatusInternalServerError,
            Message: "Internal Server Error",
        })
    }

    if mailErr := sendOTPEmail(adminCred.ServerEmail, adminCred.Email, mailHtml); mailErr != nil {
        logger.Error("Attempted admin access couldn't be fullfilled\n\tReason:", mailErr.Error())
        mem.AdminLoginOTP.Destroy(pendingToken)
        return c.Status(http.StatusInternalServerError).JSON(types.ErrorResp{
            Code:    fiber.StatusInternalServerError,
            Message: "Internal Server Error",
        })
    }

    // render the actual OTP-entry HTMX fragment here, with
    // pendingToken as a hidden field.
    c.Locals("pending_token", pendingToken)
    c.Locals(types.CORenderBodyOnly, true)
    return renderer.Renderer(c, nil, pages.OTPForm(c))
}

func buildEmailHTML(c fiber.Ctx, code *string) (*strings.Builder, error) {
    var buf strings.Builder
    if err := components.OTPEmail(*code).Render(c.RequestCtx(), &buf); err != nil {
        return nil, fmt.Errorf("render email template: %w", err)
    }

    return &buf, nil
}

func sendOTPEmail(from, to string, body *strings.Builder) error {
    var cfg, err = libmailer.LoadConfig()
    if err != nil {
        return err
    }
    return libmailer.SendMail(
        cfg,
        from,
        to,
        "Your admin login code",
        body.String(),
        nil, nil, nil,
    )
}

