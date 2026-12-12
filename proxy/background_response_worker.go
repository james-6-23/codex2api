package proxy

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/codex2api/database"
)

const (
	backgroundPollBatch    = 8
	backgroundPollInterval = 5 * time.Second
	backgroundPollTimeout  = 15 * time.Second
)

// StartBackgroundResponseWorker only polls previously accepted responses.
// Leases and terminal settlement are persisted so other replicas can take over.
func (h *Handler) StartBackgroundResponseWorker(ctx context.Context) {
	if h == nil || h.db == nil || ctx.Err() != nil {
		return
	}
	worker := backgroundResponseWorker{db: h.db, poll: h.pollBackgroundResponse}
	go worker.run(ctx)
}

type backgroundResponseWorker struct {
	db          *database.DB
	poll        func(context.Context, string) error
	nextCleanup time.Time
}

func (w *backgroundResponseWorker) run(ctx context.Context) {
	for ctx.Err() == nil {
		w.runBatch(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(backgroundPollInterval):
		}
	}
}

func (w *backgroundResponseWorker) runBatch(ctx context.Context, now time.Time) {
	if !now.Before(w.nextCleanup) {
		cleanupCtx, cancel := context.WithTimeout(ctx, backgroundPollInterval)
		err := w.db.DeleteExpiredResponseBindings(cleanupCtx, now.Unix())
		cancel()
		w.nextCleanup = now.Add(time.Hour)
		if err != nil && ctx.Err() == nil {
			log.Print("Background response cleanup failed")
			w.nextCleanup = now.Add(time.Minute)
		}
	}
	if ctx.Err() != nil {
		return
	}
	leaseCtx, cancel := context.WithTimeout(ctx, backgroundPollInterval)
	ids, err := w.db.LeaseDueResponses(leaseCtx, now.Unix(), backgroundPollBatch)
	cancel()
	// A database error can occur after some leases have already been won.
	if err != nil && ctx.Err() == nil {
		log.Print("Background response lease acquisition failed")
	}
	var workers sync.WaitGroup
	var failed atomic.Int32
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		workers.Go(func() {
			pollCtx, cancel := context.WithTimeout(ctx, backgroundPollTimeout)
			defer cancel()
			if err := w.poll(pollCtx, id); err != nil {
				failed.Add(1)
			}
		})
	}
	workers.Wait()
	// Neither provider diagnostics nor response IDs belong in application logs.
	if n := failed.Load(); n > 0 && ctx.Err() == nil {
		log.Printf("Background response polls failed: %d of %d", n, len(ids))
	}
}
