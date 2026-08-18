package api

import (
    "path/filepath"

    "git.jelius.dev/jelius-sama/Portfolio/mem"
    "git.jelius.dev/jelius-sama/Portfolio/types"
    "github.com/gofiber/fiber/v3"
    "github.com/jelius-sama/logger"
)

var pow *mem.PoWChallengeStore

func GetPowCtx() *mem.PoWChallengeStore {
    if pow == nil {
        pow = mem.NewPoWChallengeStore(5)
    }
    return pow
}

// No matter how this handler is invoked, the code physically cannot reach
// `getAdminCredential()` without going through the middleware.
func GetPublicKey(c fiber.Ctx) error {
    if _, err := GetPowCtx().VerifyAndConsume(c, mem.PoWStagePublicKey); err != nil {
        return c.Status(fiber.StatusUnauthorized).JSON(types.ErrorResp{
            Code:    fiber.StatusUnauthorized,
            Message: "Attempted unauthorized access will have bad consequences. You have been warned!",
        })
    }

    var adminCreds, credErr = getAdminCredential()
    if credErr != nil {
        logger.Error(credErr)
        return c.Status(fiber.StatusUnauthorized).JSON(types.ErrorResp{
            Code:    fiber.StatusUnauthorized,
            Message: "Attempted unauthorized access will have bad consequences. You have been warned!",
        })
    }

    return c.SendFile(filepath.Join(types.EVDataDir.Get().Value, filepath.Dir(adminCreds.PrivateKeyPath), "public.pem"))
}

