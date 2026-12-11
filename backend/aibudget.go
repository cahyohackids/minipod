package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Daily AI token budget.
//
// Credits from the Sumopod sandbox are free, but every AI call costs real
// upstream quota. Wallet balance alone cannot protect us, so we also cap
// how many tokens can be used per day: per user and for all of MiniPod.
// Counters live in Redis and reset at 00:00 UTC.

const (
	defaultAIDailyUserTokens     int64 = 20000
	defaultAIDailyGlobalTokens   int64 = 100000
	defaultAIMaxCompletionTokens int64 = 2048
	aiBudgetKeyTTLSeconds              = 48 * 60 * 60
)

var (
	ErrAIBudgetExceeded = errors.New("daily AI token budget exceeded")
	ErrAIBudgetConfig   = errors.New("invalid AI budget configuration")
)

// aiBudgetPrefix is a variable only so tests can use their own keys.
var aiBudgetPrefix = "aibudget"

type aiBudgetLimits struct {
	User   int64
	Global int64
}

// aiBudgetFromEnv returns the limits. Unset means the safe default;
// set but invalid fails closed instead of silently allowing everything.
func aiBudgetFromEnv() (aiBudgetLimits, error) {
	user, err := positiveEnv("AI_DAILY_USER_TOKENS", defaultAIDailyUserTokens)
	if err != nil {
		return aiBudgetLimits{}, err
	}
	global, err := positiveEnv("AI_DAILY_GLOBAL_TOKENS", defaultAIDailyGlobalTokens)
	if err != nil {
		return aiBudgetLimits{}, err
	}
	return aiBudgetLimits{User: user, Global: global}, nil
}

func positiveEnv(name string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, ErrAIBudgetConfig
	}
	return value, nil
}

// Checks both counters and adds to both only if both stay within their
// limits. Lua runs atomically in Redis, so parallel requests cannot all
// pass the check before any of them adds (check-then-act race).
var aiBudgetReserveScript = redis.NewScript(`
	local user = tonumber(redis.call("GET", KEYS[1]) or "0")
	local global = tonumber(redis.call("GET", KEYS[2]) or "0")
	local tokens = tonumber(ARGV[1])

	if user + tokens > tonumber(ARGV[2]) then
		return 1
	end
	if global + tokens > tonumber(ARGV[3]) then
		return 2
	end

	redis.call("INCRBY", KEYS[1], tokens)
	redis.call("EXPIRE", KEYS[1], ARGV[4])
	redis.call("INCRBY", KEYS[2], tokens)
	redis.call("EXPIRE", KEYS[2], ARGV[4])
	return 0
`)

// aiBudgetHold is the worst-case token count taken from today's budget
// before calling upstream. Unused tokens are given back afterwards.
type aiBudgetHold struct {
	userKey   string
	globalKey string
	tokens    int64
}

func reserveAIBudget(
	ctx context.Context,
	rdb *redis.Client,
	userID string,
	tokens int64,
	limits aiBudgetLimits,
	now time.Time,
) (aiBudgetHold, error) {

	if userID == "" || tokens <= 0 {
		return aiBudgetHold{}, ErrAIBudgetConfig
	}

	day := now.UTC().Format("2006-01-02")
	hold := aiBudgetHold{
		userKey:   aiBudgetPrefix + ":user:" + userID + ":" + day,
		globalKey: aiBudgetPrefix + ":global:" + day,
		tokens:    tokens,
	}

	result, err := aiBudgetReserveScript.Run(
		ctx, rdb,
		[]string{hold.userKey, hold.globalKey},
		tokens, limits.User, limits.Global, aiBudgetKeyTTLSeconds,
	).Int64()
	if err != nil {
		return aiBudgetHold{}, err
	}
	if result != 0 {
		return aiBudgetHold{}, ErrAIBudgetExceeded
	}

	return hold, nil
}

// adjust replaces the worst-case hold with the tokens really used.
// Unused tokens go back; if upstream used more than the hold, the extra
// is added, so the counters always match the real upstream spend.
// It uses the same day's keys as the hold, even if midnight passed.
func (h aiBudgetHold) adjust(rdb *redis.Client, usedTokens int64) {
	if h.tokens == 0 || usedTokens < 0 {
		return
	}
	delta := usedTokens - h.tokens
	if delta == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	pipe := rdb.TxPipeline()
	pipe.IncrBy(ctx, h.userKey, delta)
	pipe.IncrBy(ctx, h.globalKey, delta)
	_, _ = pipe.Exec(ctx)
}
