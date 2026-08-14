// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package renderer

import (
    "git.jelius.dev/jelius-sama/Portfolio/template/pages"
    "github.com/gofiber/fiber/v3"
    "github.com/jelius-sama/logger"
)

func (v *ViewManager) RenderDashboard(c fiber.Ctx) error {
    if metadata, err := GetMetadata(c); err != nil {
        logger.Error(c.Path(), err.Error())
        return fiber.NewError(fiber.StatusInternalServerError, "Internal Server Error")
    } else {
        return Renderer(c, metadata, pages.Dashboard())
    }
}

