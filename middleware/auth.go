package middleware

import (
    "time"

    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "github.com/gofiber/fiber/v3"
)

func IsAdmin(c fiber.Ctx) error {
    if c.Path() == "/login" {
        if k := c.Cookies("auth_token"); len(k) != 0 {
            var expiresAt, ok = mem.AdminSession.Get(k)
            if ok && !time.Now().After(expiresAt) {
                if err := mem.AdminSession.Touch(k); err == nil {
                    if len(c.Get("HX-Request")) != 0 {
                        c.Set("HX-Redirect", "/dashboard")
                        return c.SendStatus(fiber.StatusNoContent)
                    }

                    // Standard fallback browser redirect
                    return c.Redirect().To("/dashboard")
                }
            }
        }
        return c.Next()
    }

    // Dashboard should only be reachable when the user is logged in as admin
    if c.Path() == "/dashboard" {
        if k := c.Cookies("auth_token"); len(k) != 0 {
            var expiresAt, ok = mem.AdminSession.Get(k)
            if ok && !time.Now().After(expiresAt) {
                if err := mem.AdminSession.Touch(k); err == nil {
                    return c.Next()
                }
            }
        }

        return ErrHandler(c, fiber.NewError(fiber.StatusNotFound, "Not Found"))
    }

    return ErrHandler(c, fiber.NewError(fiber.StatusBadRequest, "Bad Request"))
}

