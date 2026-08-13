package middleware

import (
    "time"

    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "github.com/gofiber/fiber/v3"
)

// NOTE:
// Tested using the following commands:
// ❯ ENCRYPTED_PASS=$(echo -n "real-real-password" | openssl pkeyutl -encrypt -pubin -inkey /path/to/public.pem -pkeyopt rsa_padding_mode:oaep -pkeyopt rsa_oaep_md:sha512 -pkeyopt rsa_mgf1_md:sha512 | base64 | tr -d '\n')
// ❯ curl -v -X POST http://localhost:6969/api/authenticate \
//   -c cookies.txt \
//   -d "email=personal@jelius.dev" \
//   --data-urlencode "password=${ENCRYPTED_PASS}"
// ❯ curl -v -X GET http://localhost:6969/dashboard \
//   -b cookies.txt

func IsAdmin(c fiber.Ctx) error {
    if c.Path() == "/login" {
        if k := c.Cookies("auth_token"); len(k) != 0 {
            var expiresAt, ok = mem.AdminSession.Get(k)
            if ok && !time.Now().After(expiresAt) {
                if err := mem.AdminSession.Touch(k); err == nil {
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

