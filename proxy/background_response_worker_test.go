package proxy

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex2api/database"
)

func TestBackgroundResponseWorkerLeasesAndCancellation(t *testing.T) {
	db := newTestModelRegistryDB(t)
	ctx := t.Context()
	now := time.Now().Add(time.Minute)
	for index := range 10 {
		b := database.ResponseBinding{ID: fmt.Sprintf("reserve_%d", index), APIKeyID: 1, AccountID: 1, Background: true, CreatedAt: time.Now().Unix()}
		if err := db.ReserveBackgroundResponse(ctx, b, 0); err != nil {
			t.Fatal(err)
		}
		reservation := b.ID
		b.ID = fmt.Sprintf("resp_%d", index)
		b.Status = "queued"
		b.ExpiresAt = now.Add(time.Hour).Unix()
		if index == 9 {
			b.ExpiresAt = now.Unix()
		}
		if err := db.BindResponse(ctx, b, reservation); err != nil {
			t.Fatal(err)
		}
	}
	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	started := make(chan string, 10)
	var stopped atomic.Int32
	worker := backgroundResponseWorker{db: db, poll: func(ctx context.Context, id string) error {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
			t.Error("missing poll timeout")
		}
		started <- id
		<-ctx.Done()
		stopped.Add(1)
		return ctx.Err()
	}}
	done := make(chan struct{})
	go func() { worker.runBatch(batchCtx, now); close(done) }()
	seen := map[string]bool{}
	for range 8 {
		select {
		case id := <-started:
			if seen[id] || id == "resp_9" {
				t.Fatalf("unexpected lease %q", id)
			}
			seen[id] = true
		case <-time.After(3 * time.Second):
			t.Fatal("polls were not dispatched concurrently")
		}
	}
	if b, err := db.ResponseBinding(ctx, "resp_9"); err != nil || b != nil {
		t.Fatalf("expired binding retained: %v / %v", b, err)
	}
	// A concurrent replica can only pick the ninth due job.
	next := backgroundResponseWorker{db: db, poll: func(_ context.Context, id string) error {
		if seen[id] {
			t.Errorf("leased twice: %q", id)
		}
		seen[id] = true
		return nil
	}}
	next.runBatch(ctx, now)
	next.runBatch(ctx, now.Add(5*time.Second))
	if len(seen) != 9 {
		t.Fatalf("distinct leases=%d", len(seen))
	}
	cancel()
	select {
	case <-done:
		if stopped.Load() != 8 {
			t.Fatalf("stopped polls=%d", stopped.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("batch did not stop after cancellation")
	}
}
