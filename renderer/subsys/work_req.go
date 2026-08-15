// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package subsys_renderer

import (
    "fmt"
    "strings"

    "git.jelius.dev/jelius-sama/Portfolio/db"
    "git.jelius.dev/jelius-sama/Portfolio/renderer"
    "git.jelius.dev/jelius-sama/Portfolio/template/subsys"
    "git.jelius.dev/jelius-sama/Portfolio/types"
    "github.com/gofiber/fiber/v3"
    "github.com/jelius-sama/logger"
)

func RenderWorkReq(c fiber.Ctx) error {
    c.Locals(types.COTemplNoHeader, true)
    c.Locals(types.CORenderFullPage, true)

    var faviconPath string
    var pageQuery = `
        SELECT image_path FROM home_page
        ORDER BY updated_at DESC
        LIMIT 1
    `

    if err := db.DB.QueryRowContext(c, pageQuery).Scan(
        &faviconPath,
    ); err != nil {
        logger.Error(err)
        faviconPath = ""
    }

    var links []types.MLink

    if len(faviconPath) != 0 {
        links = append(links, types.MLink{
            Rel:  "icon",
            Href: fmt.Sprintf("%s/%s", types.EVAssetCDNHostname.Get().Value, faviconPath),
        })
    }

    return renderer.Renderer(c, new(types.Metadata{
        Title:       fmt.Sprintf("Work Request · %s", strings.Title(types.EVDomainname.Get().Value)),
        Description: "Hire me for freelance projects and collaborations",
        Links:       links,
    }), subsys_templates.WorkRequest())
}

