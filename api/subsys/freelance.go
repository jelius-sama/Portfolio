package subsys_api

import (
    "crypto/sha512"
    "encoding/hex"
    "fmt"
    "net"
    "net/http"
    "net/url"
    "os"
    "path/filepath"
    "regexp"
    "strings"
    "sync"
    "time"

    "git.jelius.dev/jelius-sama/Portfolio/api"
    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "git.jelius.dev/jelius-sama/Portfolio/template/subsys"
    "git.jelius.dev/jelius-sama/Portfolio/types"
    "git.jelius.dev/jelius-sama/Portfolio/types/subsys"
    "github.com/gofiber/fiber/v3"
    libmailer "github.com/jelius-sama/libmailer/api"
    "github.com/jelius-sama/logger"
)

const (
    maxRequestsPerIdentity = 6
    minIntervalBetweenReqs = 60 * time.Second
    banDuration            = 3 * 365 * 24 * time.Hour // 3 years
    maxFileSize            = 10 << 20                 // 10 MB per file
    MaxFormMemory          = 32 << 20                 // 32 MB total in-memory for multipart
)

// identityRecord tracks request history for one hashed identity.
// The identity is SHA-512(email + ":" + canonicalIP) — the raw values
// are never stored. Checking an incoming request hashes the same way
// and compares.
type identityRecord struct {
    mu          sync.Mutex
    count       int       // total accepted requests so far
    lastSeen    time.Time // time of the most recent accepted request
    bannedUntil time.Time // zero value means not banned
}

type rateLimiter struct {
    entries *mem.Store[[64]byte, *identityRecord]
}

var limiter = &rateLimiter{
    entries: mem.NewStore[[64]byte, *identityRecord](),
}

var unsafeChars = regexp.MustCompile(`[^a-zA-Z0-9._\-]`)

// safeFilename strips characters that are unsafe in Unix file paths so
// the original filename can be used directly on disk without shell-escaping.
func safeFilename(name string) string {
    var base = filepath.Base(name) // drop any path component sent by the client
    var safe = unsafeChars.ReplaceAllString(base, "_")
    if len(safe) == 0 || safe == "." {
        return "_attachment"
    }
    return safe
}

// tempDirForIdentity creates (if necessary) a subdirectory under os.TempDir()
// whose name is the hex-encoded SHA-512 of the identity key — the same digest
// already used for rate-limiting, so no new raw data is introduced.
// The directory name is therefore safe for all Unix filesystems.
//
// The caller is responsible for calling os.RemoveAll on the returned path
// once the email has been sent.
func tempDirForIdentity(key [64]byte) (string, error) {
    var dirName = hex.EncodeToString(key[:]) // 64 lowercase hex chars, filesystem-safe
    var dir = filepath.Join(os.TempDir(), "workreq_"+dirName)
    if err := os.MkdirAll(dir, 0o700); err != nil {
        return "", fmt.Errorf("create temp dir: %w", err)
    }
    return dir, nil
}

// identityHash derives a 64-byte SHA-512 digest from the normalized
// email and IP. This is the only form in which the identity is stored.
// To check a future request, call the same function and compare digests.
func identityHash(email, ip string) [64]byte {
    return sha512.Sum512([]byte(strings.ToLower(strings.TrimSpace(email)) + ":" + ip))
}

// canonicalIP returns the real client IP, unwrapping common proxy headers.
// It strips the port and normalizes IPv6 so the hash is stable.
func canonicalIP(c fiber.Ctx) string {
    // Trust X-Forwarded-For only for the first (leftmost) hop, which is
    // the actual client when sitting behind a single trusted reverse proxy.
    if fwd := c.Get("X-Forwarded-For"); len(fwd) != 0 {
        if first := strings.SplitN(fwd, ",", 2)[0]; len(first) != 0 {
            if ip := net.ParseIP(strings.TrimSpace(first)); ip != nil {
                return ip.String()
            }
        }
    }
    if realIP := c.Get("X-Real-IP"); len(realIP) != 0 {
        if ip := net.ParseIP(strings.TrimSpace(realIP)); ip != nil {
            return ip.String()
        }
    }
    var host, _, err = net.SplitHostPort(c.IP())
    if err != nil {
        // `c.IP()` had no port (shouldn't happen in practice)
        if ip := net.ParseIP(c.IP()); ip != nil {
            return ip.String()
        }
        return c.IP()
    }
    if ip := net.ParseIP(host); ip != nil {
        return ip.String()
    }
    return host
}

// check returns whether the identity is allowed to make a new request.
// It does NOT mutate state — call admit() only after you've verified
// the rest of the request is valid.
func (rl *rateLimiter) check(key [64]byte) subsys_types.DenyReason {
    var rec, exists = rl.entries.Get(key)
    if !exists {
        return subsys_types.DRNilAndAllow
    }

    rec.mu.Lock()
    defer rec.mu.Unlock()

    var now = time.Now()

    // Banned indefinitely (well, for 3 years from the ban timestamp).
    if !rec.bannedUntil.IsZero() && now.Before(rec.bannedUntil) {
        return subsys_types.DRBanned
    }

    // Within the 60-second sliding window from the last accepted request.
    if now.Sub(rec.lastSeen) < minIntervalBetweenReqs {
        return subsys_types.DRTooFast
    }

    return subsys_types.DRNilAndAllow
}

// admit records a successful request for the given key.
// Must be called only after check() returned allowed AND the request
// has been fully validated — do not admit on parse errors.
func (rl *rateLimiter) admit(key [64]byte) {
    // GetOrSet atomically fetches the existing record or creates one —
    // this closes the same "two goroutines both see a miss and both
    // create their own record" race that GetOrSet already fixed for the
    // PoW in-flight store. The original code avoided this only because
    // the whole method ran under one global lock.
    var rec, _ = rl.entries.GetOrSet(key, &identityRecord{})

    rec.mu.Lock()
    defer rec.mu.Unlock()

    rec.count++
    rec.lastSeen = time.Now()

    // If this request pushes them to the max, ban from now.
    if rec.count >= maxRequestsPerIdentity {
        rec.bannedUntil = time.Now().Add(banDuration)
    }
}

// buildEmailHTML renders the HTML body for the work-request email.
func buildEmailHTML(ctx fiber.Ctx, req subsys_types.WorkReq) (string, error) {
    data := subsys_types.EmailData{
        Name:         req.Name,
        Email:        req.Email,
        Phone:        req.Phone,
        Service:      req.Service,
        Title:        req.Title,
        Description:  req.Description,
        TechPref:     req.TechPref,
        TimelineDays: req.TimelineDays,
        DailyRate:    req.DailyRate,
        Notes:        req.Notes,
        Attachments:  req.Attachments,
        ReceivedAt:   time.Now().UTC().Add(5*time.Hour + 30*time.Minute).Format("2 Jan 2006, 15:04 IST"),
    }

    var buf strings.Builder
    if err := subsys_templates.WorkRequestEmail(data).Render(ctx.RequestCtx(), &buf); err != nil {
        return "", fmt.Errorf("render email template: %w", err)
    }

    return buf.String(), nil
}

// TODO: Maybe consider streaming request body instead of consuming at once
// Implications: might require refactoring on other API handleres, needs careful research and consideration
func WorkRequest(c fiber.Ctx) error {
    var parsedHostname, hostnameParseErr = url.Parse(types.EVHostname.Get().Value)
    if hostnameParseErr != nil {
        return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
            Message: "Something went wrong!",
        })
    }

    var origin = c.Get("Origin")
    if origin == fmt.Sprintf("%s://work.%s", parsedHostname.Scheme, parsedHostname.Hostname()) ||
        origin == fmt.Sprintf("%s://freelance.%s", parsedHostname.Scheme, parsedHostname.Hostname()) {
        c.Set("Access-Control-Allow-Origin", origin)
    }
    c.Set("Vary", "Origin")
    c.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
    if requestedHeaders := c.Get("Access-Control-Request-Headers"); len(requestedHeaders) != 0 {
        c.Set("Access-Control-Allow-Headers", requestedHeaders)
    }

    var get = func(field string) string {
        return strings.TrimSpace(c.FormValue(field))
    }

    var email = get("email")
    if len(email) == 0 {
        return c.Status(fiber.StatusBadRequest).JSON(types.ErrorRespLegacy{
            Message: "email is required",
        })
    }

    // Rate-limit check (before doing any more work)
    var ip = canonicalIP(c)
    var key = identityHash(email, ip)

    switch limiter.check(key) {
    case subsys_types.DRBanned:
        return c.Status(fiber.StatusUnauthorized).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusUnauthorized,
            Message: "This email address has been permanently blocked from sending work requests.",
        })
    case subsys_types.DRTooFast:
        return c.Status(fiber.StatusUnauthorized).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusUnauthorized,
            Message: "Please wait at least 60 seconds between requests.",
        })
    }

    var req = subsys_types.WorkReq{
        Name:         get("name"),
        Email:        email,
        Phone:        get("phone"),
        Service:      get("service"),
        Title:        get("title"),
        Description:  get("description"),
        TechPref:     get("tech_pref"),
        TimelineDays: get("timeline_days"),
        DailyRate:    get("daily_rate"),
        Notes:        get("notes"),
    }

    // Required fields — return 400 before admitting so a bad form submit
    // does not consume one of the 6 allowed requests.
    var missing = []string{}
    if len(req.Name) == 0 {
        missing = append(missing, "name")
    }
    if len(req.Service) == 0 {
        missing = append(missing, "service")
    }
    if len(req.Title) == 0 {
        missing = append(missing, "title")
    }
    if len(req.Description) == 0 {
        missing = append(missing, "description")
    }
    if len(req.TimelineDays) == 0 {
        missing = append(missing, "timeline_days")
    }
    if len(req.DailyRate) == 0 {
        missing = append(missing, "daily_rate")
    }

    if len(missing) > 0 {
        return c.Status(fiber.StatusBadRequest).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusUnauthorized,
            Message: "missing required fields",
        })
    }

    // Attachments: write to per-identity temp dir
    //
    // We write each file to os.TempDir()/workreq_<hex-identity>/<safeFilename>
    // so libmailer can attach them by path. The directory is removed after
    // the email send regardless of outcome, keeping temp storage clean.

    var tempDir string // set only when there is at least one attachment

    // Parse the multipart form, keeping at most maxFormMemory in RAM.
    var form, multipartFormErr = c.MultipartForm()
    if multipartFormErr != nil {
        return c.Status(fiber.StatusBadRequest).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusUnauthorized,
            Message: "invalid multipart form",
        })
    }

    if len(form.File["attachments"]) > 0 {
        var err error
        tempDir, err = tempDirForIdentity(key)
        if err != nil {
            return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
                Code:    fiber.StatusInternalServerError,
                Message: "could not prepare upload directory",
            })
        }

        for _, fileHeader := range form.File["attachments"] {
            if fileHeader.Size > maxFileSize {
                os.RemoveAll(tempDir)
                return c.Status(fiber.StatusRequestEntityTooLarge).JSON(types.ErrorRespLegacy{
                    Code:    fiber.StatusRequestEntityTooLarge,
                    Message: fmt.Sprintf("file %q exceeds the 10 MB limit", fileHeader.Filename),
                })
            }

            // Open the file briefly to sniff the MIME type
            var src, err = fileHeader.Open()
            if err != nil {
                os.RemoveAll(tempDir)
                return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
                    Code:    fiber.StatusInternalServerError,
                    Message: "could not read attachment",
                })
            }

            // Sniff MIME type from the first 512 bytes
            var sniff = make([]byte, 512)
            var mimeType string

            if n, err := src.Read(sniff); err != nil {
                return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
                    Code:    fiber.StatusInternalServerError,
                    Message: "could not read attachment",
                })
            } else {
                mimeType = http.DetectContentType(sniff[:n])
                src.Close() // Close immediately; Fiber handles saving the file data
            }

            var destPath = filepath.Join(tempDir, safeFilename(fileHeader.Filename))

            // Differentiate duplicate safe names so they don't overwrite each other
            if _, statErr := os.Stat(destPath); statErr == nil {
                var ext = filepath.Ext(destPath)
                var base = strings.TrimSuffix(destPath, ext)
                destPath = fmt.Sprintf("%s_%d%s", base, time.Now().UnixNano(), ext)
            }

            // Fiber Helper: Saves the multipart file header directly to the target destination
            if err := c.SaveFile(fileHeader, destPath); err != nil {
                os.RemoveAll(tempDir)
                return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
                    Code:    fiber.StatusInternalServerError,
                    Message: "could not write attachment to disk",
                })
            }

            req.Attachments = append(req.Attachments, subsys_types.AttachmentMeta{
                Filename: fileHeader.Filename,
                Size:     fileHeader.Size,
                MIMEType: mimeType,
                TempPath: destPath,
            })
        }
    }

    // Admit (consume one slot)
    // Only reached if all validation passed and files are safely on disk.
    limiter.admit(key)

    // Ensure temp files are always removed, whether the send succeeds or not.
    if len(tempDir) != 0 {
        defer os.RemoveAll(tempDir)
    }

    // Build email HTML
    var htmlBody, templRenderErr = buildEmailHTML(c, req)
    if templRenderErr != nil {
        logger.Error(templRenderErr)
        return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusInternalServerError,
            Message: "Something went wrong!",
        })
    }

    var adminCreds, adminCredsErr = api.GetAdminCredential()
    if adminCredsErr != nil {
        logger.Error(adminCredsErr)
        return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusInternalServerError,
            Message: "Something went wrong!",
        })
    }

    var cfg, err = libmailer.LoadConfig()
    if err != nil {
        logger.Error(err)
        return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusInternalServerError,
            Message: "Something went wrong!",
        })
    }

    // Collect temp paths for libmailer — the files already exist on disk.
    var attachPaths = make([]string, 0, len(req.Attachments))
    for _, a := range req.Attachments {
        attachPaths = append(attachPaths, a.TempPath)
    }

    if err := libmailer.SendMail(
        cfg,
        cfg.From,
        adminCreds.WorkEmail,
        fmt.Sprintf("Work Req: %s", req.Title),
        htmlBody,
        []string{adminCreds.Email},
        nil,
        attachPaths,
    ); err != nil {
        logger.Error(err)
        return c.Status(fiber.StatusInternalServerError).JSON(types.ErrorRespLegacy{
            Code:    fiber.StatusInternalServerError,
            Message: "Something went wrong!",
        })
    }

    return c.SendStatus(fiber.StatusAccepted)
}

