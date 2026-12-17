package database

import (
	"testing"
	"time"

	ic "github.com/codex2api/internal/intelligencecheck"
)

func TestIntelligenceCheckRepeatedEnablePreservesDue(t *testing.T) {
	db := intelligenceDB(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	s, err := db.GetIntelligenceCheckSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Enabled = true
	if _, err = db.SaveIntelligenceCheckSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	id := intelligenceAccount(t, db)
	intelligenceRun(t, db, id, now, "21")
	due := now.Add(time.Second + time.Duration(s.IntervalSeconds)*time.Second)
	for range 2 {
		if err := db.SetIntelligenceCheckEnabled(ctx, []int64{id}, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := intelligenceHoldState(t, db, id).NextDueAt; got == nil || !got.Equal(due) {
		t.Fatalf("repeated enable changed deadline: got %v want %v", got, due)
	}
	if n, err := db.EnqueueDueIntelligenceChecks(ctx, due.Add(-time.Millisecond), 1); err != nil || n != 0 {
		t.Fatalf("early automatic run: n=%d err=%v", n, err)
	}
	// A real off -> on transition still opts into an immediate check.
	for _, enabled := range []bool{false, true} {
		if err := db.SetIntelligenceCheckEnabled(ctx, []int64{id}, enabled); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := db.EnqueueDueIntelligenceChecks(ctx, due.Add(-time.Millisecond), 1); err != nil || n != 1 {
		t.Fatalf("re-enabled account: n=%d err=%v", n, err)
	}
}

func TestIntelligenceCheckStaleAutomaticTiming(t *testing.T) {
	for _, change := range []string{"settings", "manual", "credentials", "expiry", "future", "disabled", "quota"} {
		t.Run(change, func(t *testing.T) {
			db := intelligenceDB(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			s, err := db.GetIntelligenceCheckSettings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			s.Enabled, s.Action, s.DegradeThreshold = true, "pause", 1
			if s, err = db.SaveIntelligenceCheckSettings(ctx, s); err != nil {
				t.Fatal(err)
			}
			id := intelligenceAccount(t, db)
			if change == "quota" {
				hold := func(int64, string) (time.Time, bool) { return now.Add(time.Second), true }
				if n, err := db.EnqueueDueIntelligenceChecks(ctx, now, 1, hold); err != nil || n != 0 {
					t.Fatal(n, err)
				}
				now = now.Add(time.Second)
			}
			if n, err := db.EnqueueDueIntelligenceChecks(ctx, now, 1); err != nil || n != 1 {
				t.Fatal(n, err)
			}
			r, err := db.ClaimIntelligenceCheck(ctx, "worker", now, time.Minute)
			if err != nil || r == nil || r.Source != "automatic" {
				t.Fatal(r, err)
			}
			switch change {
			case "manual":
				err = db.SetAccountEnabled(ctx, id, true)
			case "credentials", "quota":
				_, err = db.conn.ExecContext(ctx, "UPDATE accounts SET credential_generation=credential_generation+1 WHERE id=$1", id)
			default:
				s.Enabled = change != "disabled"
				s.IntervalSeconds = 720
				s.AdaptiveEnabled = change == "future"
				s, err = db.SaveIntelligenceCheckSettings(ctx, s)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := intelligenceHoldState(t, db, id)
			finish := now.Add(time.Second)
			if change == "expiry" {
				finish = time.UnixMilli(r.LeaseUntil)
				if n, err := db.ExpireIntelligenceCheckLeases(ctx, finish); err != nil || n != 1 {
					t.Fatal(n, err)
				}
			} else {
				ok, err := db.FinishIntelligenceCheck(ctx, r.ID, "worker", ic.Observation{Complete: true, Output: "wrong"}, finish)
				if err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			a := intelligenceHoldState(t, db, id)
			if a.Status != "unknown" || a.QuestionCursor != 0 || a.QualityPaused || a.DegradeStreak != 0 {
				t.Fatalf("stale result affected grading or actions: %+v", a)
			}
			if change == "disabled" {
				if a.NextDueAt != nil {
					t.Fatalf("disabled detector received a new deadline: %v", a.NextDueAt)
				}
				return
			}
			due := finish.Add(time.Duration(s.IntervalSeconds) * time.Second)
			if change == "future" {
				if before.NextDueAt == nil {
					t.Fatal("expected policy switch to set a future deadline")
				}
				due = *before.NextDueAt
			}
			if a.NextDueAt == nil || !a.NextDueAt.Equal(due) {
				t.Fatalf("next due = %v, want %v", a.NextDueAt, due)
			}
			if n, err := db.EnqueueDueIntelligenceChecks(ctx, due.Add(-time.Millisecond), 1); err != nil || n != 0 {
				t.Fatalf("stale run triggered early replay: n=%d err=%v", n, err)
			}
			if n, err := db.EnqueueDueIntelligenceChecks(ctx, due, 1); err != nil || n != 1 {
				t.Fatalf("account did not resume at deadline: n=%d err=%v", n, err)
			}
		})
	}
}
