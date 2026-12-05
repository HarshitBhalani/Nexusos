// Package ratelimit implements Redis-backed fixed-window limits and the
// login lockout policy (doc 07 "Abuse protection").
package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type Limiter struct{ rdb *redis.Client }

func New(rdb *redis.Client) *Limiter { return &Limiter{rdb: rdb} }

// Rule is "Limit events per Window".
type Rule struct {
	Name   string
	Limit  int64
	Window time.Duration
}

// Allow counts one event for subject under rule. When the limit is exceeded it
// returns false and how long until the window resets.
func (l *Limiter) Allow(ctx context.Context, r Rule, subject string) (bool, time.Duration, error) {
	key := "rl:" + r.Name + ":" + hashSubject(subject)
	pipe := l.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, r.Window)
	ttl := pipe.PTTL(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, 0, err
	}
	if incr.Val() > r.Limit {
		wait := ttl.Val()
		if wait <= 0 {
			wait = r.Window
		}
		return false, wait, nil
	}
	return true, 0, nil
}

// LoginGuard locks an email after repeated failed logins. State lives in
// Redis keyed by the (hashed) email, so unknown emails behave exactly like
// real ones and the lock can't be used to discover accounts.
type LoginGuard struct {
	rdb           *redis.Client
	MaxFailures   int64         // failures within FailureWindow before locking
	FailureWindow time.Duration // counting window
	BaseLock      time.Duration // first lock duration; doubles per repeat lock
	MaxLock       time.Duration
	LevelTTL      time.Duration // how long repeat-lock escalation is remembered
}

func NewLoginGuard(rdb *redis.Client) *LoginGuard {
	return &LoginGuard{rdb: rdb, MaxFailures: 10, FailureWindow: 15 * time.Minute,
		BaseLock: 15 * time.Minute, MaxLock: 24 * time.Hour, LevelTTL: 24 * time.Hour}
}

func guardKeys(email string) (fails, lock, level string) {
	h := hashSubject(strings.ToLower(strings.TrimSpace(email)))
	return "lg:fail:" + h, "lg:lock:" + h, "lg:lvl:" + h
}

// Locked returns the remaining lock time, or 0 if not locked.
func (g *LoginGuard) Locked(ctx context.Context, email string) (time.Duration, error) {
	_, lock, _ := guardKeys(email)
	ttl, err := g.rdb.PTTL(ctx, lock).Result()
	if err != nil {
		return 0, err
	}
	if ttl < 0 {
		return 0, nil
	}
	return ttl, nil
}

// Failure records a failed attempt and returns the lock duration if this
// failure triggered a lock.
func (g *LoginGuard) Failure(ctx context.Context, email string) (time.Duration, error) {
	fails, lock, level := guardKeys(email)
	pipe := g.rdb.TxPipeline()
	n := pipe.Incr(ctx, fails)
	pipe.ExpireNX(ctx, fails, g.FailureWindow)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	if n.Val() < g.MaxFailures {
		return 0, nil
	}
	lvl, err := g.rdb.Incr(ctx, level).Result()
	if err != nil {
		return 0, err
	}
	g.rdb.Expire(ctx, level, g.LevelTTL)
	d := g.BaseLock
	for i := int64(1); i < lvl && d < g.MaxLock; i++ {
		d *= 2
	}
	d = min(d, g.MaxLock)
	pipe = g.rdb.TxPipeline()
	pipe.Set(ctx, lock, "1", d)
	pipe.Del(ctx, fails)
	_, err = pipe.Exec(ctx)
	return d, err
}

// Success clears the failure counter (escalation level is kept for LevelTTL).
func (g *LoginGuard) Success(ctx context.Context, email string) error {
	fails, _, _ := guardKeys(email)
	return g.rdb.Del(ctx, fails).Err()
}

// hashSubject keeps raw emails and IPs out of Redis keys.
func hashSubject(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}
