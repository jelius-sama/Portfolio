// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package renderer

import (
    "strings"

    "git.jelius.dev/jelius-sama/Portfolio/template"
    "git.jelius.dev/jelius-sama/Portfolio/template/components"
    "git.jelius.dev/jelius-sama/Portfolio/types"

    "github.com/a-h/templ"
    "github.com/gofiber/fiber/v3"
    "github.com/jelius-sama/logger"
)

type ViewManager struct{}

func New() *ViewManager {
    return &ViewManager{}
}

func Renderer(c fiber.Ctx, metadata *types.Metadata, bodyContent templ.Component) error {
    var page types.PageContext = types.PageContext{}
    var buf strings.Builder

    if condition := c.Locals(types.CORenderBodyOnly); condition != nil && condition.(bool) == true {
        page.HasInternalOverride = true
        page.IsPartial = true
        page.TargetPart = types.TPUndefined.Into(types.TPBody.String())
    }

    if condition := c.Locals(types.CORenderHeadOnly); condition != nil && condition.(bool) == true {
        page.HasInternalOverride = true
        page.IsPartial = true
        page.TargetPart = types.TPUndefined.Into(types.TPHead.String())
    }

    if condition := c.Locals(types.CORenderHeadAndBody); condition != nil && condition.(bool) == true {
        page.HasInternalOverride = true
        page.IsPartial = true
        page.TargetPart = types.TPUndefined.Into(types.TPBoth.String())
    }

    if condition := c.Locals(types.CORenderFullPage); condition == nil || condition.(bool) != true {
        if page.HasInternalOverride == false {
            page.DetermineRenderMode(c)
        }
        if (page.IsPartial && page.TargetPart != types.TPBody) || !page.IsPartial {
            page.Metadata = metadata
        }

        logger.Debug("Rendering page\n\tIsPartial:", page.IsPartial, "\n\tTargetPart:", "'"+page.TargetPart.String()+"'")

        if page.IsPartial {
            switch page.TargetPart {
            case types.TPHead:
                if err := template.Metadata(page.Metadata).Render(c.RequestCtx(), &buf); err != nil {
                    logger.Error(err)
                    return fiber.NewError(fiber.StatusInternalServerError, "Internal Server Error")
                }

                c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
                return c.SendString(buf.String())
            case types.TPBody:
                if err := bodyContent.Render(c.RequestCtx(), &buf); err != nil {
                    logger.Error(err)
                    return fiber.NewError(fiber.StatusInternalServerError, "Internal Server Error")
                }
                return c.SendString(buf.String())
            case types.TPBoth:
                if err := bodyContent.Render(c.RequestCtx(), &buf); err != nil {
                    return fiber.NewError(fiber.StatusInternalServerError, "Internal Server Error")
                }
                template.Metadata(page.Metadata).Render(c.RequestCtx(), &buf)

                c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
                return c.SendString(buf.String())
            default:
                return fiber.NewError(fiber.StatusBadRequest, "Invalid SPA Target")
            }
        }
    } else {
        page.Metadata = metadata
    }

    var fullPage templ.Component = template.Base(c, page.Metadata, bodyContent, components.Footer())

    if err := fullPage.Render(c.Req().RequestCtx(), &buf); err != nil {
        return fiber.NewError(fiber.StatusInternalServerError, "Internal Server Error")
    }

    c.Set(fiber.HeaderContentType, fiber.MIMETextHTMLCharsetUTF8)
    return c.SendString(buf.String())
}

