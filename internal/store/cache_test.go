package store_test

import (
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/store"
)

func TestQueueIdempotent(t *testing.T) {
	c := store.NewUploadCache()
	pu := &store.PendingUpload{ID: "u1", IdempotencyKey: "key-1", Record: domain.PatrolRecord{ID: "r1"}}
	if !c.Queue(pu) {
		t.Fatal("first queue should succeed")
	}
	if c.Queue(&store.PendingUpload{ID: "u2", IdempotencyKey: "key-1", Record: domain.PatrolRecord{ID: "r2"}}) {
		t.Fatal("duplicate idempotency key should not be queued")
	}
	if c.Count() != 1 {
		t.Fatalf("count=%d want 1", c.Count())
	}
}

func TestDueAndBackoff(t *testing.T) {
	c := store.NewUploadCache()
	now := time.Now()
	c.Queue(&store.PendingUpload{ID: "u1", IdempotencyKey: "k1", NextAttempt: now})
	c.Queue(&store.PendingUpload{ID: "u2", IdempotencyKey: "k2", NextAttempt: now.Add(time.Hour)})
	due := c.Due(now)
	if len(due) != 1 || due[0].ID != "u1" {
		t.Fatalf("due=%v want only u1", due)
	}
	c.MarkAttempted("u1", "boom", now, time.Minute)
	if due = c.Due(now); len(due) != 0 {
		t.Fatalf("after backoff due=%d want 0", len(due))
	}
	pu := c.Due(now.Add(2 * time.Minute))
	if len(pu) != 1 {
		t.Fatalf("after backoff elapsed due=%d want 1", len(pu))
	}
	if pu[0].Attempts != 1 || pu[0].LastError != "boom" {
		t.Fatalf("attempts=%d lastError=%q", pu[0].Attempts, pu[0].LastError)
	}
}

func TestMarkDeliveredAndRemove(t *testing.T) {
	c := store.NewUploadCache()
	now := time.Now()
	c.Queue(&store.PendingUpload{ID: "u1", IdempotencyKey: "k1", NextAttempt: now})
	c.MarkDelivered("u1")
	if c.Count() != 0 {
		t.Fatalf("count=%d want 0 after delivered", c.Count())
	}
	c.Remove("u1")
	if len(c.Pending()) != 0 {
		t.Fatalf("pending=%d want 0 after remove", len(c.Pending()))
	}
}
