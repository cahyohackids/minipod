package main

import (
	"os"
	"strings"
)

// cookieSecure is true in production (HTTPS). Set MINIPOD_COOKIE_SECURE=1.
func cookieSecure() bool {
	return os.Getenv("MINIPOD_COOKIE_SECURE") == "1"
}

// listenAddr defaults to loopback so only Caddy can reach the backend.
func listenAddr() string {
	if addr := os.Getenv("MINIPOD_LISTEN_ADDR"); addr != "" {
		return addr
	}
	return "127.0.0.1:8080"
}

// registrationAllowed: empty MINIPOD_REGISTRATION_ALLOWLIST keeps signup open
// (local dev); otherwise only the listed comma-separated emails may register.
func registrationAllowed(email string) bool {
	raw := strings.TrimSpace(os.Getenv("MINIPOD_REGISTRATION_ALLOWLIST"))
	if raw == "" {
		return true
	}
	for _, allowed := range strings.Split(raw, ",") {
		if strings.ToLower(strings.TrimSpace(allowed)) == email {
			return true
		}
	}
	return false
}
