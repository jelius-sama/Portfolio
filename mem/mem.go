// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

// Package mem provides small in-process, concurrency-safe key-value
// primitives used by short-lived caches and session stores elsewhere in
// this package. Store is the bare primitive; TTLStore adds expiry and
// background sweeping on top of it. Everything else in this package
// (htmxCache*, adminSession*) is a thin, feature-prefixed layer over one
// of these two — there is exactly one place expiry/cleanup logic lives.
package mem

import (
    "sync"
    "time"
)

// Store is a generic, concurrency-safe in-memory key-value store.
type Store[K comparable, V any] struct {
    m sync.Map
}

func NewStore[K comparable, V any]() *Store[K, V] {
    return &Store[K, V]{}
}

func (s *Store[K, V]) Set(key K, value V) {
    s.m.Store(key, value)
}

func (s *Store[K, V]) Get(key K) (V, bool) {
    val, ok := s.m.Load(key)
    if !ok {
        var zero V
        return zero, false
    }
    return val.(V), true
}

// GetOrSet atomically returns the existing value for key if one is already
// present, otherwise stores and returns value. The bool reports whether an
// existing value was found. Use this instead of Get-then-Set when two
// goroutines might race to create the same key (e.g. singleflight
// coordination) — Get-then-Set has a window where both goroutines see a
// miss and both proceed to create their own entry.
func (s *Store[K, V]) GetOrSet(key K, value V) (V, bool) {
    actual, loaded := s.m.LoadOrStore(key, value)
    return actual.(V), loaded
}

func (s *Store[K, V]) Delete(key K) {
    s.m.Delete(key)
}

// Range iterates over all items in the store safely.
func (s *Store[K, V]) Range(f func(key K, value V) bool) {
    s.m.Range(func(k, v any) bool {
        return f(k.(K), v.(V))
    })
}

// entry wraps a stored value with its absolute expiry time. Unexported —
// TTLStore is the only thing that should know values are wrapped this way.
type entry[V any] struct {
    val       V
    expiresAt time.Time
}

// TTLStore is a key-value store whose entries expire after a TTL and are
// swept by a background goroutine. Composition, not embedding, on purpose:
// embedding *Store[K, entry[V]] would promote Get/Set/Range with the
// internal entry[V] wrapper type in their signatures, leaking storage
// details into the public API.
type TTLStore[K comparable, V any] struct {
    store   *Store[K, entry[V]]
    ttl     time.Duration
    onSweep func(removed int)
    stopCh  chan struct{}
}

// NewTTLStore creates a TTLStore whose entries expire after ttl and are
// swept on the given interval. onSweep, if non-nil, is called once per
// sweep pass with the number of entries removed (only when >0) — useful
// for feature-specific logging. Pass nil to skip it.
func NewTTLStore[K comparable, V any](ttl, sweepInterval time.Duration, onSweep func(removed int)) *TTLStore[K, V] {
    s := &TTLStore[K, V]{
        store:   NewStore[K, entry[V]](),
        ttl:     ttl,
        onSweep: onSweep,
        stopCh:  make(chan struct{}),
    }
    s.startSweeper(sweepInterval)
    return s
}

func (s *TTLStore[K, V]) startSweeper(interval time.Duration) {
    ticker := time.NewTicker(interval)
    go func() {
        defer ticker.Stop()
        for {
            select {
            case <-ticker.C:
                s.Sweep()
            case <-s.stopCh:
                return
            }
        }
    }()
}

// Sweep removes all expired entries immediately. The background ticker
// calls this on its own; it's exported so callers can also trigger it
// on demand (tests, manual admin action).
func (s *TTLStore[K, V]) Sweep() int {
    now := time.Now()
    removed := 0
    s.store.Range(func(k K, e entry[V]) bool {
        if now.After(e.expiresAt) {
            s.store.Delete(k)
            removed++
        }
        return true
    })
    if removed > 0 && s.onSweep != nil {
        s.onSweep(removed)
    }
    return removed
}

// SetTTL stores value under key, expiring after the store's configured TTL.
func (s *TTLStore[K, V]) SetTTL(key K, value V) {
    s.store.Set(key, entry[V]{val: value, expiresAt: time.Now().Add(s.ttl)})
}

// GetTTL reads a value, re-validating expiry on the read path too (in case
// it expired since the last sweep pass reached it).
func (s *TTLStore[K, V]) GetTTL(key K) (V, bool) {
    e, ok := s.store.Get(key)
    if !ok {
        var zero V
        return zero, false
    }
    if time.Now().After(e.expiresAt) {
        s.store.Delete(key)
        var zero V
        return zero, false
    }
    return e.val, true
}

// GetTTLExpiry is GetTTL plus the entry's absolute expiry time, for callers
// that want to report "expires at X" without storing the expiry twice.
func (s *TTLStore[K, V]) GetTTLExpiry(key K) (val V, expiresAt time.Time, ok bool) {
    e, found := s.store.Get(key)
    if !found {
        return val, expiresAt, false
    }
    if time.Now().After(e.expiresAt) {
        s.store.Delete(key)
        return val, expiresAt, false
    }
    return e.val, e.expiresAt, true
}

func (s *TTLStore[K, V]) Delete(key K) {
    s.store.Delete(key)
}

// Stop halts the background sweeper. Rarely needed for process-lifetime
// singletons, but useful for tests or a store that's genuinely torn down.
func (s *TTLStore[K, V]) Stop() {
    close(s.stopCh)
}

// SetKeepExpiry updates the value for an existing key WITHOUT resetting its
// expiry, unlike SetTTL (which always sets expiresAt to now+ttl). Use this
// when updating part of a value — e.g. flipping one flag — where extending
// the original deadline would be wrong. Returns false if key doesn't
// currently exist (nothing to preserve the expiry of).
func (s *TTLStore[K, V]) SetKeepExpiry(key K, value V) bool {
    e, ok := s.store.Get(key)
    if !ok {
        return false
    }
    s.store.Set(key, entry[V]{val: value, expiresAt: e.expiresAt})
    return true
}

