package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"

	"github.com/redis/go-redis/v9"
)

const sessionTTL = 24 * time.Hour

func generateSessionToken() (string, error) {
	bytes := make([]byte, 32)

	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func hashSessionToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func createSession(
	ctx context.Context,
	rdb *redis.Client,
	userID string,
) (string, error) {

	token, err := generateSessionToken()

	if err != nil {
		return "", err
	}
	key := "session:" + hashSessionToken(token)

	err = rdb.Set(ctx, key, userID, sessionTTL).Err()

	if err != nil {
		return "", err
	}

	return token, nil
}
