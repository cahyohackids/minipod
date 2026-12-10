package main

import "os"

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
