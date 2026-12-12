package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestResponseBindings(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "responses.db")
			if driver == "postgres" {
				dsn = os.Getenv("CODEX2API_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("requires isolated CODEX2API_TEST_POSTGRES_DSN")
				}
			}
			// Independent handles exercise the database locks across replicas,
			// including SQLite where a single handle has its own writer gate.
			open := func() *DB {
				t.Helper()
				db, err := New(driver, dsn)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				return db
			}
			db, replica := open(), open()
			t.Run("reservation", func(t *testing.T) { testResponseReservation(t, db, replica) })
			t.Run("settlement", func(t *testing.T) { testResponseSettlement(t, db, replica) })
		})
	}
}

func responseBindingFixture(t *testing.T, db *DB) ResponseBinding {
	t.Helper()
	const account = 8765
	id, err := db.InsertAPIKeyWithOptions(t.Context(), APIKeyInput{
		Name: "background response test", Key: "sk-background-" + uuid.NewString(), QuotaLimit: 100,
		Limits: APIKeyLimits{ScopeLimits: []APIKeyScopeLimit{{ScopeType: APIKeyScopeTypeAccount, ScopeID: account, QuotaCost: 10}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"response_bindings", "usage_log_hourly", "usage_logs", "api_key_scope_counters"} {
			if _, err := db.conn.Exec("DELETE FROM "+table+" WHERE api_key_id = $1", id); err != nil {
				t.Error(err)
			}
		}
		if err := db.DeleteAPIKey(context.Background(), id); err != nil {
			t.Error(err)
		}
	})
	return ResponseBinding{
		ID: "resp_" + uuid.NewString(), APIKeyID: id, AccountID: account, CredentialGeneration: 3,
		Status: "queued", Background: true, Stream: true, CreatedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(25 * time.Hour).Unix(),
		ResponseMetadata: ResponseMetadata{Model: "alias", EffectiveModel: "gpt-6.3-astra", RequestID: uuid.NewString(), Effort: "persistent", Domain: "relay-fingerprint"},
	}
}

// Return the index of the only successful caller after all contenders finish.
func raceResponseBinding(t *testing.T, db, replica *DB, run func(*DB, int) (bool, error)) int {
	t.Helper()
	start := make(chan struct{})
	var group sync.WaitGroup
	var results [12]bool
	for i := range results {
		group.Go(func() {
			conn := db
			if i%2 != 0 {
				conn = replica
			}
			<-start
			won, err := run(conn, i)
			if err != nil {
				t.Errorf("contender %d: %v", i, err)
			}
			results[i] = won
		})
	}
	close(start)
	group.Wait()
	winner := -1
	for i, won := range results {
		if won {
			if winner >= 0 {
				t.Fatalf("multiple winners: %v", results)
			}
			winner = i
		}
	}
	if winner < 0 {
		t.Fatal("no winner")
	}
	return winner
}

func testResponseReservation(t *testing.T, db, replica *DB) {
	ctx := t.Context()
	b := responseBindingFixture(t, db)
	reservationID := func(i int) string { return fmt.Sprintf("reserve_%s_%d", b.ID, i) }
	winner := raceResponseBinding(t, db, replica, func(conn *DB, i int) (bool, error) {
		pending := b
		pending.ID = reservationID(i)
		err := conn.ReserveBackgroundResponse(ctx, pending, 1)
		if errors.Is(err, ErrResponseConcurrency) {
			return false, nil
		}
		return err == nil, err
	})
	reservation := reservationID(winner)
	pending, err := db.ResponseBinding(ctx, reservation)
	if err != nil || pending == nil || pending.Status != "submitting" || pending.ExpiresAt <= time.Now().Unix() || pending.ExpiresAt >= b.ExpiresAt {
		t.Fatalf("unexpected provisional binding: %+v / %v", pending, err)
	}
	other := responseBindingFixture(t, db)
	if err := replica.BindResponse(ctx, other, reservation); !errors.Is(err, ErrResponseBindingConflict) {
		t.Fatalf("wrong key promoted reservation: %v", err)
	}
	stale := b
	stale.CredentialGeneration++
	if err := replica.BindResponse(ctx, stale, reservation); !errors.Is(err, ErrResponseBindingConflict) {
		t.Fatalf("changed credentials promoted reservation: %v", err)
	}
	expired := other
	expired.ID = "reserve_expired_" + other.ID
	if err := db.ReserveBackgroundResponse(ctx, expired, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.ExecContext(ctx, "UPDATE response_bindings SET expires_at=$1 WHERE response_id=$2", time.Now().Unix(), expired.ID); err != nil {
		t.Fatal(err)
	}
	if err := replica.BindResponse(ctx, other, expired.ID); !errors.Is(err, ErrResponseBindingConflict) {
		t.Fatalf("expired reservation accepted before cleanup: %v", err)
	}
	if err := replica.BindResponse(ctx, b, reservation); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ResponseBinding(ctx, reservation); err != nil || got != nil {
		t.Fatalf("provisional id survived promotion: %+v / %v", got, err)
	}
	if err := db.ReleaseResponseReservation(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	other.Background = false
	other.ID = b.ID
	if err := db.BindResponse(ctx, other, ""); err == nil {
		t.Fatal("duplicate id accepted for another owner")
	}
	if got, err := db.ResponseBinding(ctx, b.ID); err != nil || got == nil || *got != b {
		t.Fatalf("accepted binding overwritten: %+v / %v", got, err)
	}

	next := b
	next.ID = "reserve_next_" + b.ID
	if err := db.ReserveBackgroundResponse(ctx, next, 1); !errors.Is(err, ErrResponseConcurrency) {
		t.Fatalf("accepted job lost its slot: %v", err)
	}
	now := time.Now().Unix()
	if _, err := db.conn.ExecContext(ctx, "UPDATE response_bindings SET expires_at=$1 WHERE response_id=$2", now, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := replica.ReserveBackgroundResponse(ctx, next, 1); err != nil {
		t.Fatalf("expired job occupied a slot: %v", err)
	}
	if err := db.DeleteExpiredResponseBindings(ctx, now); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{b.ID, expired.ID} {
		if got, err := replica.ResponseBinding(ctx, id); err != nil || got != nil {
			t.Fatalf("expired row at cleanup boundary: %+v / %v", got, err)
		}
	}
	if got, err := replica.ResponseBinding(ctx, next.ID); err != nil || got == nil || got.Status != "submitting" {
		t.Fatalf("cleaned up live reservation: %+v / %v", got, err)
	}
	if err := replica.ReleaseResponseReservation(ctx, next.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ResponseBinding(ctx, next.ID); err != nil || got != nil {
		t.Fatalf("release kept reservation: %+v / %v", got, err)
	}
}

func testResponseSettlement(t *testing.T, db, replica *DB) {
	ctx := t.Context()
	b := responseBindingFixture(t, db)
	pending := b
	pending.ID = "reserve_" + b.ID
	if err := db.ReserveBackgroundResponse(ctx, pending, 1); err != nil {
		t.Fatal(err)
	}
	if err := db.BindResponse(ctx, b, pending.ID); err != nil {
		t.Fatal(err)
	}
	usage := &UsageLogInput{
		AccountID: b.AccountID, APIKeyID: b.APIKeyID, RequestID: b.RequestID,
		Model: b.Model, EffectiveModel: b.EffectiveModel, ReasoningEffort: b.Effort,
		Channel: UpstreamChannelCodex, Endpoint: "/v1/responses", StatusCode: 200,
		InputTokens: 10000, OutputTokens: 500, TotalTokens: 10500, Stream: b.Stream,
	}
	cost := UsageLogUserBilledCost(usage)
	if cost <= 0 {
		t.Fatal("expected billable usage")
	}
	check := func(want ResponseBinding, count int) {
		t.Helper()
		if got, err := replica.ResponseBinding(ctx, b.ID); err != nil || got == nil || *got != want {
			t.Fatalf("binding=%+v, want %+v / %v", got, want, err)
		}
		for _, query := range []string{
			"SELECT COUNT(*), COALESCE(SUM(user_billed),0) FROM usage_logs WHERE api_key_id=$1",
			"SELECT COALESCE(SUM(requests),0), COALESCE(SUM(user_billed),0) FROM usage_log_hourly WHERE api_key_id=$1",
		} {
			var requests int
			var billed float64
			if err := replica.conn.QueryRowContext(ctx, query, b.APIKeyID).Scan(&requests, &billed); err != nil || requests != count {
				t.Fatalf("requests=%d, want %d: %s / %v", requests, count, query, err)
			}
			assertFloatEqual(t, billed, float64(count)*cost)
		}
		key, err := replica.GetAPIKeyByID(ctx, b.APIKeyID)
		if err != nil {
			t.Fatal(err)
		}
		assertFloatEqual(t, key.QuotaUsed, float64(count)*cost)
		assertFloatEqual(t, key.TotalUsed, float64(count)*cost)
		scopes, err := replica.ListAPIKeyScopeCounters(ctx, b.APIKeyID)
		if err != nil {
			t.Fatal(err)
		}
		scope := scopes[APIKeyScopeCounterKey{ScopeType: APIKeyScopeTypeAccount, ScopeID: b.AccountID}]
		if scope.UsedRequests != int64(count) || scope.UsedTokens != int64(count*usage.TotalTokens) {
			t.Fatalf("scope counter not atomic: %+v", scope)
		}
		assertFloatEqual(t, scope.UsedCost, float64(count)*cost)
	}
	terminal := b
	terminal.Status = "completed"
	stale := terminal
	stale.CredentialGeneration++
	if won, err := db.SettleBackgroundResponse(ctx, stale, usage); err != nil || won {
		t.Fatalf("stale credentials: won=%v err=%v", won, err)
	}

	// Inject a conflict only when the quota is debited, after the status,
	// usage row and scope have been written. Both drivers support this index.
	sentinel := responseBindingFixture(t, db)
	index := fmt.Sprintf("test_background_rollback_%d", b.APIKeyID)
	stmt := fmt.Sprintf("CREATE UNIQUE INDEX %s ON api_keys ((1)) WHERE id=%d OR (id=%d AND quota_used>0)", index, sentinel.APIKeyID, b.APIKeyID)
	if _, err := db.conn.ExecContext(ctx, stmt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.conn.Exec("DROP INDEX IF EXISTS " + index); err != nil {
			t.Error(err)
		}
	})
	if won, err := db.SettleBackgroundResponse(ctx, terminal, usage); err == nil || won {
		t.Fatalf("failed transaction won=%v err=%v", won, err)
	}
	check(b, 0)
	if _, err := db.conn.ExecContext(ctx, "DROP INDEX "+index); err != nil {
		t.Fatal(err)
	}
	raceResponseBinding(t, db, replica, func(conn *DB, _ int) (bool, error) {
		return conn.SettleBackgroundResponse(ctx, terminal, usage)
	})
	late := terminal
	late.Status = "cancelled"
	if won, err := replica.SettleBackgroundResponse(ctx, late, usage); err != nil || won {
		t.Fatalf("later terminal event won=%v err=%v", won, err)
	}
	terminal.Settled = true
	check(terminal, 1)
	if err := db.ReserveBackgroundResponse(ctx, pending, 1); err != nil {
		t.Fatalf("settled job still occupied a slot: %v", err)
	}
}
