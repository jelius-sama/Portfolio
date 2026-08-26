// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package middleware

import (
    "fmt"
    "strings"

    "git.jelius.dev/jelius-sama/Portfolio/renderer"
    "git.jelius.dev/jelius-sama/Portfolio/template/pages"
    "github.com/gofiber/fiber/v3"
    "github.com/jelius-sama/logger"
)

var PseudoPath map[int]string = map[int]string{
    fiber.StatusNotFound:            "#not_found",
    fiber.StatusInternalServerError: "#internal_server_error",
}

func ErrHandler(c fiber.Ctx, err error) error {
    c.Response().Header.Del("Cache-Control")
    var code int
    if err == nil {
        logger.Panic("Expected error got nil, panicked to prevent nil pointer deference, this should be caught by panic handler middleware.")
    }

    if e, ok := err.(*fiber.Error); ok {
        code = e.Code
    }

    if path := c.Path(); strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/assets/") {
        if err := c.Status(code).JSON(fiber.Map{
            "status":  code,
            "message": err.Error(),
        }); err != nil {
            logger.Panic(err)
        }
        return nil
    }

    pp, exists := PseudoPath[code]
    if !exists {
        if err := c.Status(code).JSON(fiber.Map{
            "status":  fiber.StatusBadRequest,
            "message": "Bad Request, keep trying and your IP will be banned I don't care about CGNAT your entire ISP will be fucked.",
        }); err != nil {
            logger.Panic(err)
        }
        return nil
    }

    c.Locals("pseudo_path", pp)
    if metadata, metadataErr := renderer.GetMetadata(c); metadataErr != nil {
        logger.Panic(metadataErr)
    } else {
        c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
        c.Status(code)

        if renderErr := renderer.Renderer(c, metadata, pages.Error(code, err)); renderErr != nil {
            logger.Panic(fmt.Sprintf(
                "double fault in error middleware:\n"+
                    " -> Original Error: %v\n"+
                    " -> Render Error  : %v",
                err, renderErr,
            ))
        }
    }

    return nil
}

