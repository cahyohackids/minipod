package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"
)

func logoutHandler(rdb *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		cookie, err := r.Cookie("minipod_session")

		if err == nil && cookie.Value != "" {
			ctx, cancel := context.WithTimeout(
				r.Context(), 3*time.Second,
			)
			defer cancel()

			key := "session:" + hashSessionToken(cookie.Value)

			if err := rdb.Del(ctx, key).Err(); err != nil {
				http.Error(w, "Logout failed", 503)
				return
			}
		}

		http.SetCookie(w, &http.Cookie{
			Name:     "minipod_session",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   cookieSecure(),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
			Expires:  time.Unix(0, 0),
		})

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"message": "Logout successful",
		})
	}
}
