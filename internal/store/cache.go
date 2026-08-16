package store

import (
	"sync"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
)

// PendingUpload is a record upload that could not be delivered because of a
// network interruption or terminal fault. It is cached locally and retried
// automatically until delivery succeeds. The OriginalTime preserves the real
// capture timestamp so that, after recovery, records are archived at their
// original time rather than the retry time (no loss, no duplication).
type PendingUpload struct {
	ID             string
	PatrolID       string
	IdempotencyKey string
	Record         domain.PatrolRecord
	OriginalTime   time.Time
	Attempts       int
	NextAttempt    time.Time
	LastError      string
	Delivered      bool
}

// UploadCache stores pending uploads and supports idempotent queuing and
// retry scheduling with linear backoff.
type UploadCache struct {
	mu      sync.Mutex
	pending map[string]*PendingUpload
}

// NewUploadCache creates an empty cache.
func NewUploadCache() *UploadCache {
	return &UploadCache{pending: make(map[string]*PendingUpload)}
}

// Queue stores a pending upload. If an upload with the same idempotency key is
// already pending, it is not duplicated; the method returns false.
func (c *UploadCache) Queue(pu *PendingUpload) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, existing := range c.pending {
		if existing.IdempotencyKey != "" && existing.IdempotencyKey == pu.IdempotencyKey {
			return false
		}
	}
	c.pending[pu.ID] = pu
	return true
}

// Due returns pending uploads ready for retry at or before now.
func (c *UploadCache) Due(now time.Time) []*PendingUpload {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*PendingUpload
	for _, pu := range c.pending {
		if !pu.Delivered && !pu.NextAttempt.After(now) {
			out = append(out, pu)
		}
	}
	return out
}

// MarkAttempted records a failed attempt and schedules the next retry using
// linear backoff.
func (c *UploadCache) MarkAttempted(id string, lastErr string, now time.Time, baseBackoff time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pu, ok := c.pending[id]
	if !ok {
		return
	}
	pu.Attempts++
	pu.LastError = lastErr
	pu.NextAttempt = now.Add(baseBackoff * time.Duration(pu.Attempts))
}

// MarkDelivered flags an upload as delivered.
func (c *UploadCache) MarkDelivered(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pu, ok := c.pending[id]; ok {
		pu.Delivered = true
	}
}

// Remove deletes an upload from the cache.
func (c *UploadCache) Remove(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, id)
}

// Pending returns all undelivered uploads.
func (c *UploadCache) Pending() []*PendingUpload {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*PendingUpload
	for _, pu := range c.pending {
		if !pu.Delivered {
			out = append(out, pu)
		}
	}
	return out
}

// Count returns the number of undelivered uploads.
func (c *UploadCache) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, pu := range c.pending {
		if !pu.Delivered {
			n++
		}
	}
	return n
}
