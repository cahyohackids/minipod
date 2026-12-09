package main

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

var rateLimitScript = redis.NewScript(`
	local count = redis.call("INCR", KEYS[1])

	if count == 1 then
		redis.call("PEXPIRE", KEYS[1], ARGV[2])
	end

	local ttl = redis.call("PTTL", KEYS[1])

	if ttl < 0 then
		redis.call("PEXPIRE", KEYS[1], ARGV[2])
		ttl = tonumber(ARGV[2])
	end

	if count > tonumber(ARGV[1]) then
		return math.max(1, ttl)
	end

	return 0
`)

func rateLimit(
	rdb *redis.Client,
	next http.HandlerFunc,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		userID, ok := r.Context().Value(userIDKey).(string)

		if !ok || userID == "" {
			writeAIError(w, 401,
				"Unauthorized", "invalid_request_error")
			return
		}

		const limit = 10
		const windowMs = 60000

		key := "ratelimit:ai:" + userID

		ctx, cancel := context.WithTimeout(
			r.Context(), 2*time.Second,
		)

		retryMs, err := rateLimitScript.Run(
			ctx,
			rdb,
			[]string{key},
			limit,
			windowMs,
		).Int64()

		cancel()

		if err != nil {
			writeAIError(w, 503,
				"Rate limit service unavailable",
				"server_error")
			return
		}

		if retryMs > 0 {
			retrySeconds := (retryMs + 999) / 1000

			w.Header().Set(
				"Retry-After",
				strconv.FormatInt(retrySeconds, 10),
			)

			writeAIError(w, 429,
				"Rate limit exceeded",
				"rate_limit_error")
			return
		}

		next.ServeHTTP(w, r)
	}
}
