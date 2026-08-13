// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package mem

// HTMXCacheStore is a short-lived, in-process response cache for Fiber v3
// route handlers. It exists to solve two things at once:
//
//  1. Avoid re-rendering the same page for a burst of concurrent identical
//     requests (singleflight-style coalescing — only the first request in a
//     window actually renders; everyone else waits on that result).
//  2. Avoid the exact bug the CDN caching layer had: a cache key that
//     ignores request headers HTMX uses to distinguish a full-page request
//     from a partial/SPA-swap request. Any header your handler branches on
//     MUST be included in the cache key, or two requests that should return
//     different content will collide into one cache entry.
//
// Usage:
//
//	blogCache := mem.NewHTMXCacheStore(5*time.Minute, "HX-Request", "HX-Target", "HX-Current-URL", "HX-Boosted")
//	routerCtx.MiddlewareHandlers[types.MHShortCache] = blogCache.Middleware()
//
//	types.Pages["/blogs"] = types.Page{
//	    Handler:  routerCtx.MiddlewareHandlers[types.MHShortCache],
//	    Handlers: []any{routerCtx.UI.RenderBlogs},
//	}
//
// Storage/expiry/sweeping is not reimplemented here — it's backed by the
// shared Store/TTLStore primitives in store.go. This file only adds the
// HTMX-specific cache key and singleflight coordination on top.

import (
    "crypto/sha256"
    "encoding/hex"
    "time"

    "github.com/gofiber/fiber/v3"
)

// htmxCacheKey identifies one cached response: method + full URL + the
// configured header set, hashed only to keep map keys a small fixed size —
// there's no security requirement here.
type htmxCacheKey string

// htmxCacheEntry is one cached response body.
type htmxCacheEntry struct {
    body        []byte
    contentType string
    status      int
}

// htmxCacheRenderCall tracks a single in-flight render for a cache key, so
// concurrent requests for the same (path + relevant headers) combination
// only trigger one actual render — everyone else blocks on <-done and
// reuses the result instead of rendering redundantly (singleflight).
type htmxCacheRenderCall struct {
    done chan struct{}
    val  htmxCacheEntry
    err  error
}

// HTMXCacheStore is a route-scoped (or app-scoped) short-lived response
// cache with request coalescing. Safe for concurrent use. Each route that
// needs caching should generally get its own store (or at least its own
// header set) rather than sharing one global store across unrelated
// routes, since the "right" header set can differ per route.
type HTMXCacheStore struct {
    entries    *TTLStore[htmxCacheKey, htmxCacheEntry]
    inFlight   *Store[htmxCacheKey, *htmxCacheRenderCall]
    headerKeys []string
}

// NewHTMXCacheStore creates a cache with the given TTL. headerKeys should
// list every request header your handlers (or DetermineRenderMode) branch
// on — HX-Request, HX-Target, etc. Anything NOT listed here is invisible to
// the cache key, so two requests that differ only in an unlisted header
// will incorrectly share a cache entry. This is the exact bug that bit the
// CDN setup — don't repeat it here.
func NewHTMXCacheStore(ttl time.Duration, headerKeys ...string) *HTMXCacheStore {
    return &HTMXCacheStore{
        entries:    NewTTLStore[htmxCacheKey, htmxCacheEntry](ttl, 30*time.Minute, nil),
        inFlight:   NewStore[htmxCacheKey, *htmxCacheRenderCall](),
        headerKeys: headerKeys,
    }
}

// key builds the cache key from method + full URL (path + query) + the
// configured header set. Hashed only to keep map keys a fixed, small size —
// there's no security requirement here, sha256 is just a convenient way to
// fold an arbitrary number of header values into one string.
func (s *HTMXCacheStore) key(c fiber.Ctx) htmxCacheKey {
    h := sha256.New()
    h.Write([]byte(c.Method()))
    h.Write([]byte{'|'})
    h.Write([]byte(c.OriginalURL()))
    for _, hk := range s.headerKeys {
        h.Write([]byte{'|'})
        h.Write([]byte(hk))
        h.Write([]byte{'='})
        h.Write([]byte(c.Get(hk)))
    }
    return htmxCacheKey(hex.EncodeToString(h.Sum(nil)))
}

// writeHTMXCacheEntry sends a cached (or freshly rendered) entry to the
// client and makes sure downstream proxies/browsers don't ALSO cache it —
// this cache is meant to live only inside your server process, not leak
// into Cloudflare or the browser and reintroduce the original bug at a
// different layer.
func writeHTMXCacheEntry(c fiber.Ctx, e htmxCacheEntry, cacheStatus string) error {
    c.Set(fiber.HeaderContentType, e.contentType)
    c.Set(fiber.HeaderCacheControl, "no-store")
    c.Set("X-Cache", cacheStatus)
    return c.Status(e.status).Send(e.body)
}

// Middleware returns a fiber.Handler you can drop in as a route's leading
// handler (the `Handler` field in your types.Page struct, in place of
// MHNoCache). Non-GET requests always pass straight through uncached.
func (s *HTMXCacheStore) Middleware() fiber.Handler {
    return func(c fiber.Ctx) error {
        if c.Method() != fiber.MethodGet {
            return c.Next()
        }

        key := s.key(c)

        if e, ok := s.entries.GetTTL(key); ok {
            return writeHTMXCacheEntry(c, e, "HIT")
        }

        // Singleflight: only the first request for a given key actually
        // renders. Every concurrent request for the same key blocks on
        // <-call.done and reuses that result instead of rendering again.
        leaderCall := &htmxCacheRenderCall{done: make(chan struct{})}
        call, loaded := s.inFlight.GetOrSet(key, leaderCall)

        if loaded {
            <-call.done
            if call.err != nil {
                return call.err
            }
            return writeHTMXCacheEntry(c, call.val, "HIT")
        }

        // We're the leader. Render SYNCHRONOUSLY on this request's own
        // goroutine — fasthttp recycles c as soon as this handler returns,
        // so c.Next() must never run in a detached goroutine after that.
        defer func() {
            s.inFlight.Delete(key)
            close(call.done)
        }()

        if err := c.Next(); err != nil {
            call.err = err
            return err
        }

        resp := c.Response()
        e := htmxCacheEntry{
            // resp.Body() returns fasthttp's internal buffer, which gets
            // reused after this request completes — it MUST be copied
            // before caching, or the cached bytes will get corrupted by a
            // later, unrelated request.
            body:        append([]byte(nil), resp.Body()...),
            contentType: string(resp.Header.ContentType()),
            status:      resp.StatusCode(),
        }
        call.val = e

        // Don't cache error responses — a transient 500 shouldn't get
        // pinned for the full TTL. The leader (and anyone already waiting
        // on it) still gets this exact response; it's just not stored for
        // future requests.
        if e.status < fiber.StatusBadRequest {
            s.entries.SetTTL(key, e)
            c.Set("X-Cache", "MISS")
        } else {
            c.Set("X-Cache", "SKIP")
        }

        c.Set(fiber.HeaderCacheControl, "no-store")
        return nil
    }
}

