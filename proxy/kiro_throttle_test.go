package proxy

import (
	"context"
	"testing"
	"time"

	"github.com/codex2api/auth"
)

func TestKiroAccountThrottleCoolsOnThirdHitInWindow(t *testing.T) {
	const id int64 = -9001
	kiroResetAccountThrottle(id)
	defer kiroResetAccountThrottle(id)
	now := time.Now()
	if kiroAccountThrottleShouldCool(id, now) || kiroAccountThrottleShouldCool(id, now.Add(time.Second)) {
		t.Fatal("first two hits must not cool the account")
	}
	if !kiroAccountThrottleShouldCool(id, now.Add(2*time.Second)) {
		t.Fatal("third hit within the window must cool the account")
	}
	if kiroAccountThrottleShouldCool(id, now.Add(3*time.Second)) {
		t.Fatal("cooling must reset the count")
	}

	// 窗口过期后重新计数。
	kiroAccountThrottleShouldCool(id, now.Add(4*time.Second))
	if kiroAccountThrottleShouldCool(id, now.Add(4*time.Second+kiroAccountThrottleHitWindow+time.Second)) {
		t.Fatal("hits outside the window must start a new count")
	}

	// 成功清零。
	kiroResetAccountThrottle(id)
	kiroAccountThrottleShouldCool(id, now)
	kiroResetAccountThrottle(id)
	if kiroAccountThrottleShouldCool(id, now) || kiroAccountThrottleShouldCool(id, now) {
		t.Fatal("success must clear earlier hits")
	}
}

func TestKiroAccountThrottleRetryBoundsAndKinds(t *testing.T) {
	account := &auth.Account{DBID: -9002}
	kiroResetAccountThrottle(account.ID())
	defer kiroResetAccountThrottle(account.ID())
	ctx := context.Background()
	throttled := `{"message":"Too many requests, please wait before trying again.","reason":"USER_REQUEST_RATE_EXCEEDED"}`

	retries := 0
	for _, body := range []string{
		`{"reason":"MONTHLY_REQUEST_COUNT"}`,
		`{"message":"5-minute credit limit exceeded","reason":"CREDIT_CONSUMPTION_RATE_EXCEEDED"}`,
		`{"message":"We detected suspicious activity and applied temporary limits to your account."}`,
	} {
		if retry, err := kiroAccountThrottleRetry(ctx, account, body, &retries); retry || err != nil || retries != 0 {
			t.Fatalf("%s must cool immediately: %v %v %d", body, retry, err, retries)
		}
	}
	if !kiroIsRequestRateThrottle(`Too many requests, please wait before trying again.`) {
		t.Fatal("plain request-rate message must be retryable")
	}
	for want := 1; want <= kiroAccountThrottleMinHits-1; want++ {
		if retry, err := kiroAccountThrottleRetry(ctx, account, throttled, &retries); !retry || err != nil || retries != want {
			t.Fatalf("hit %d: retry=%v err=%v retries=%d", want, retry, err, retries)
		}
	}
	if retry, _ := kiroAccountThrottleRetry(ctx, account, throttled, &retries); retry {
		t.Fatal("a request must stop retrying at the threshold")
	}

	kiroResetAccountThrottle(account.ID())
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	retries = 0
	if retry, err := kiroAccountThrottleRetry(canceled, account, throttled, &retries); retry || err == nil {
		t.Fatalf("canceled request must stop: retry=%v err=%v", retry, err)
	}
}
