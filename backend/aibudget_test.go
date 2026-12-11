package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// useTestBudgetKeys points the budget at keys that only this test uses,
// so the real daily counters in local Redis are never touched.
func useTestBudgetKeys(t *testing.T) *redis.Client {
	t.Helper()

	rdb, err := connectRedis()
	if err != nil {
		t.Fatalf("redis required: %v", err)
	}

	old := aiBudgetPrefix
	aiBudgetPrefix = "aibudget-test-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	prefix := aiBudgetPrefix

	t.Cleanup(func() {
		aiBudgetPrefix = old
		ctx := context.Background()
		keys, _ := rdb.Keys(ctx, prefix+":*").Result()
		if len(keys) > 0 {
			rdb.Del(ctx, keys...)
		}
		rdb.Close()
	})

	return rdb
}

func TestAIBudgetLimits(t *testing.T) {
	rdb := useTestBudgetKeys(t)
	ctx := context.Background()
	now := time.Now()
	limits := aiBudgetLimits{User: 1000, Global: 1500}

	// User limit: 600 fits, another 600 does not.
	hold, err := reserveAIBudget(ctx, rdb, "alice", 600, limits, now)
	if err != nil {
		t.Fatalf("first hold: %v", err)
	}
	if _, err := reserveAIBudget(ctx, rdb, "alice", 600, limits, now); !errors.Is(err, ErrAIBudgetExceeded) {
		t.Fatalf("over user limit: want ErrAIBudgetExceeded, got %v", err)
	}

	// Only 100 tokens were really used: 500 come back, so 600 fits again.
	hold.adjust(rdb, 100)
	if _, err := reserveAIBudget(ctx, rdb, "alice", 600, limits, now); err != nil {
		t.Fatalf("after refund: %v", err)
	}

	// Global limit: alice holds 700 of 1500, so bob cannot take 900.
	if _, err := reserveAIBudget(ctx, rdb, "bob", 900, limits, now); !errors.Is(err, ErrAIBudgetExceeded) {
		t.Fatalf("over global limit: want ErrAIBudgetExceeded, got %v", err)
	}
	if _, err := reserveAIBudget(ctx, rdb, "bob", 800, limits, now); err != nil {
		t.Fatalf("within global limit: %v", err)
	}

	// A new day starts from zero.
	if _, err := reserveAIBudget(ctx, rdb, "alice", 1000, limits, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

func TestAIBudgetConcurrent(t *testing.T) {
	rdb := useTestBudgetKeys(t)
	limits := aiBudgetLimits{User: 1000, Global: 1000000}
	now := time.Now()

	// 50 parallel requests of 100 tokens against a limit of 1000:
	// exactly 10 may pass, never more.
	var passed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := reserveAIBudget(context.Background(), rdb, "carol", 100, limits, now); err == nil {
				passed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := passed.Load(); got != 10 {
		t.Fatalf("want exactly 10 holds, got %d", got)
	}
}

func TestAIBudgetFromEnv(t *testing.T) {
	t.Setenv("AI_DAILY_USER_TOKENS", "")
	t.Setenv("AI_DAILY_GLOBAL_TOKENS", "")
	limits, err := aiBudgetFromEnv()
	if err != nil || limits.User != defaultAIDailyUserTokens || limits.Global != defaultAIDailyGlobalTokens {
		t.Fatalf("defaults: got %+v %v", limits, err)
	}

	for _, bad := range []string{"0", "-5", "abc", "1e9"} {
		t.Setenv("AI_DAILY_USER_TOKENS", bad)
		if _, err := aiBudgetFromEnv(); !errors.Is(err, ErrAIBudgetConfig) {
			t.Fatalf("%q must fail closed, got %v", bad, err)
		}
	}
}

func TestChatCompletionsBudgetFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := openTestDB(t, ctx)
	defer db.Close()
	rdb := useTestBudgetKeys(t)

	// Fake upstream: "fail" -> HTTP 500, "big" -> reports 300 prompt
	// tokens (more than AI_MAX_PROMPT_TOKENS), "think" -> 85 completion
	// tokens even when max_tokens is 16 (like a reasoning model),
	// otherwise 10 + 5 tokens.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if strings.Contains(body, `"fail"`) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		prompt, completion := 10, 5
		if strings.Contains(body, `"big"`) {
			prompt = 300
		}
		if strings.Contains(body, `"think"`) {
			completion = 85
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, prompt, completion, prompt+completion)
	}))
	defer upstream.Close()

	t.Setenv("AI_UPSTREAM_BASE_URL", upstream.URL)
	t.Setenv("AI_UPSTREAM_API_KEY", "test-secret")
	t.Setenv("AI_MODEL_ID", "test-model")
	t.Setenv("AI_INPUT_PRICE", "10")
	t.Setenv("AI_OUTPUT_PRICE", "20")
	t.Setenv("AI_MAX_PROMPT_TOKENS", "100")
	t.Setenv("AI_MAX_COMPLETION_TOKENS", "200")
	// Must be >= 100 + max(200, 1024). Each request holds 100 + 200 = 300.
	t.Setenv("AI_DAILY_USER_TOKENS", "1200")
	t.Setenv("AI_DAILY_GLOBAL_TOKENS", "1000000")

	userID := createTestUserWithWallet(t, ctx, db)
	if _, err := applyTransaction(ctx, db, userID, 1000*1000000, "topup", "test-ai-topup-"+userID); err != nil {
		t.Fatal(err)
	}

	handler := chatCompletionsHandler(db, rdb)
	call := func(prompt string) int {
		maxTokens := "128"
		if prompt == "think" {
			maxTokens = "16"
		}
		body := `{"model":"test-model","max_tokens":` + maxTokens + `,"messages":[{"role":"user","content":"` + prompt + `"}]}`
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), userIDKey, userID))
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec.Code
	}
	wallet := func() (balance, reserved int64) {
		if err := db.QueryRow(ctx, `SELECT balance, reserved_balance FROM wallets WHERE user_id = $1`, userID).Scan(&balance, &reserved); err != nil {
			t.Fatal(err)
		}
		return
	}
	day := time.Now().UTC().Format("2006-01-02")
	userKey := aiBudgetPrefix + ":user:" + userID + ":" + day
	globalKey := aiBudgetPrefix + ":global:" + day
	used := func() (user, global int64) {
		user, _ = rdb.Get(ctx, userKey).Int64()
		global, _ = rdb.Get(ctx, globalKey).Int64()
		return
	}

	const start = int64(1000 * 1000000)
	const costPerCall = int64(10*10 + 5*20) // 200 microcredits
	const maxCost = int64(100*10 + 200*20)  // 5000 microcredits

	// 1. Success: charged for real usage; budget keeps 15 tokens.
	if code := call("hello"); code != http.StatusOK {
		t.Fatalf("call 1: want 200, got %d", code)
	}
	if b, r := wallet(); b != start-costPerCall || r != 0 {
		t.Fatalf("after call 1: balance %d reserved %d", b, r)
	}
	if u, g := used(); u != 15 || g != 15 {
		t.Fatalf("after call 1: budget user %d global %d, want 15", u, g)
	}

	// 1b. Upstream ignores max_tokens=16 and returns 85 completion
	//     tokens. Within the ceiling (200), so it succeeds and is charged
	//     for real usage: 10*10 + 85*20 = 1800. Budget: 15 + 95 = 110.
	if code := call("think"); code != http.StatusOK {
		t.Fatalf("call 1b: want 200, got %d", code)
	}
	const thinkCost = int64(10*10 + 85*20)
	if b, r := wallet(); b != start-costPerCall-thinkCost || r != 0 {
		t.Fatalf("after call 1b: balance %d reserved %d", b, r)
	}
	if u, _ := used(); u != 110 {
		t.Fatalf("after call 1b: budget %d, want 110", u)
	}

	// 2. Upstream fails: credits released (not stuck as reserved), but
	//    the 300-token hold stays counted. Budget: 110 + 300 = 410.
	if code := call("fail"); code != http.StatusBadGateway {
		t.Fatalf("call 2: want 502, got %d", code)
	}
	if b, r := wallet(); b != start-costPerCall-thinkCost || r != 0 {
		t.Fatalf("failed call must not charge or keep a reservation: balance %d reserved %d", b, r)
	}
	var pending int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM ai_reservations WHERE user_id = $1 AND status = 'pending'`, userID).Scan(&pending)
	if pending != 0 {
		t.Fatalf("want no pending reservations, got %d", pending)
	}
	if u, _ := used(); u != 410 {
		t.Fatalf("after failed call: budget %d, want 410", u)
	}

	// 3. Prompt bigger than allowed: upstream really used 305 tokens.
	//    The budget must count all 305 (not just the 300 hold), and the
	//    reservation is settled at the reserved maximum.
	if code := call("big"); code != http.StatusBadGateway {
		t.Fatalf("call 3: want 502, got %d", code)
	}
	if u, g := used(); u != 410+305 || g != 410+305 {
		t.Fatalf("oversized usage: budget user %d global %d, want %d", u, g, 410+305)
	}
	if b, r := wallet(); b != start-costPerCall-thinkCost-maxCost || r != 0 {
		t.Fatalf("oversized usage: balance %d reserved %d", b, r)
	}
	db.QueryRow(ctx, `SELECT COUNT(*) FROM ai_reservations WHERE user_id = $1 AND status = 'pending'`, userID).Scan(&pending)
	if pending != 0 {
		t.Fatalf("oversized usage left %d pending reservations", pending)
	}

	// 4. Pretend most of today's budget is used: 900 + 300 = 1200 fits.
	rdb.Set(ctx, userKey, 900, time.Hour)
	if code := call("hello again"); code != http.StatusOK {
		t.Fatalf("call 4: want 200, got %d", code)
	}

	// 5. 915 + 300 > 1200: blocked before any money moves.
	before, _ := wallet()
	if code := call("one more"); code != http.StatusTooManyRequests {
		t.Fatalf("call 5: want 429, got %d", code)
	}
	if after, r := wallet(); after != before || r != 0 {
		t.Fatalf("budget block must not touch the wallet: %d -> %d, reserved %d", before, after, r)
	}

	// 6. A user limit smaller than one maximum request is a config error.
	t.Setenv("AI_DAILY_USER_TOKENS", "500")
	if code := call("hello"); code != http.StatusServiceUnavailable {
		t.Fatalf("misconfigured limit: want 503, got %d", code)
	}
}
