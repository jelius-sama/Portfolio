// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (c) 2026 Jelius Basumatary

package mem

import (
    "fmt"
    "sync"
    "time"

    "github.com/jelius-sama/logger"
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

func (s *Store[K, V]) GetOrSet(key K, value V) (V, bool) {
    actual, loaded := s.m.LoadOrStore(key, value)
    return actual.(V), loaded
}

func (s *Store[K, V]) Delete(key K) {
    s.m.Delete(key)
}

func (s *Store[K, V]) Range(f func(key K, value V) bool) {
    s.m.Range(func(k, v any) bool {
        return f(k.(K), v.(V))
    })
}

type entry[V any] struct {
    val       V
    expiresAt time.Time
}

type TTLStore[K comparable, V any] struct {
    store   *Store[K, entry[V]]
    ttl     time.Duration
    onSweep func(removed int)
    stopCh  chan struct{}
}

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

func (s *TTLStore[K, V]) Sweep() int {
    now := time.Now()
    removed := 0
    s.store.Range(func(k K, e entry[V]) bool {
        if now.After(e.expiresAt) {
            logger.Info(fmt.Sprintf("[mem.Sweep] Expired key removed: %v", k))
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

func (s *TTLStore[K, V]) SetTTL(key K, value V) {
    exp := time.Now().Add(s.ttl)
    logger.Info(fmt.Sprintf("[mem.SetTTL] Storing key=%q | expiresAt=%v", key, exp.Format(time.RFC3339Nano)))
    s.store.Set(key, entry[V]{val: value, expiresAt: exp})
}

func (s *TTLStore[K, V]) GetTTL(key K) (V, bool) {
    logger.Info(fmt.Sprintf("[mem.GetTTL] Looking up key=%q", key))
    e, ok := s.store.Get(key)
    if !ok {
        logger.Info(fmt.Sprintf("[mem.GetTTL] Cache MISS for key=%q. Dumping raw map keys below:", key))
        s.store.Range(func(k K, v entry[V]) bool {
            logger.Info(fmt.Sprintf(" -> RAW MAP CONTAINS: key=%q | expiresAt=%v", k, v.expiresAt.Format(time.RFC3339Nano)))
            return true
        })
        var zero V
        return zero, false
    }
    if time.Now().After(e.expiresAt) {
        logger.Info(fmt.Sprintf("[mem.GetTTL] Cache HIT but EXPIRED for key=%q", key))
        s.store.Delete(key)
        var zero V
        return zero, false
    }
    logger.Info(fmt.Sprintf("[mem.GetTTL] Cache HIT and VALID for key=%q", key))
    return e.val, true
}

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
    logger.Info(fmt.Sprintf("[mem.Delete] Deleting key=%q", key))
    s.store.Delete(key)
}

func (s *TTLStore[K, V]) Stop() {
    close(s.stopCh)
}

func (s *TTLStore[K, V]) SetKeepExpiry(key K, value V) bool {
    e, ok := s.store.Get(key)
    if !ok {
        logger.Info(fmt.Sprintf("[mem.SetKeepExpiry] FAILED: key=%q not found", key))
        return false
    }
    logger.Info(fmt.Sprintf("[mem.SetKeepExpiry] Updating state for key=%q | retaining expiresAt=%v", key, e.expiresAt.Format(time.RFC3339Nano)))
    s.store.Set(key, entry[V]{val: value, expiresAt: e.expiresAt})
    return true
}

