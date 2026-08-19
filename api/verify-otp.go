package api

import (
    "time"

    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "git.jelius.dev/jelius-sama/Portfolio/types"
    "github.com/gofiber/fiber/v3"
)

func VerifyOTP(c fiber.Ctx) error {
    var pendingToken = c.FormValue("pending_token")
    var submittedCode = c.FormValue("code")

    if len(pendingToken) == 0 || len(submittedCode) == 0 {
        return c.Status(fiber.StatusBadRequest).JSON(types.ErrorResp{
            Code:    fiber.StatusBadRequest,
            Message: "Bad Request",
        })
    }

    // TODO: Maybe it would be better to move out logic from `mem` package into the handler
    // This was the `mem` package handles exclusively `.Get()`, `.Has()`, `.Destroy()`, etc.
    var found, correct, exhausted = mem.AdminLoginOTP.Verify(pendingToken, submittedCode)

    if !found || exhausted {
        // Invalid, expired, or just used up its last attempt — same
        // outcome either way: full restart required.
        // TODO: Make sure this refreshes the page
        // NOTE: standard redirect is intercepted by HTMX
        c.Set("HX-Redirect", "/login")
        return c.SendStatus(fiber.StatusUnauthorized)
    }

    if !correct {
        // Still-valid token, wrong code, attempts remain — client stays
        // on the OTP form and can retry.
        return c.Status(fiber.StatusUnauthorized).JSON(types.ErrorResp{
            Code:    fiber.StatusUnauthorized,
            Message: "Incorrect code. Please try again.",
        })
    }

    // pendingToken doubles as the session token — see design note.
    c.Cookie(&fiber.Cookie{
        Name:     "auth_token",
        Value:    pendingToken,
        Expires:  time.Now().Add(6 * time.Hour),
        HTTPOnly: true,
        Secure:   true,
        SameSite: "Strict",
    })

    mem.AdminSession.Create(pendingToken)

    return c.SendStatus(fiber.StatusNoContent)
}

