package common

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useVerificationMiniRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()

	previousRedisEnabled := RedisEnabled
	previousRDB := RDB
	previousValidMinutes := VerificationValidMinutes

	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	require.NoError(t, client.Ping(context.Background()).Err())

	RedisEnabled = true
	RDB = client
	VerificationValidMinutes = 10
	t.Cleanup(func() {
		_ = client.Close()
		RedisEnabled = previousRedisEnabled
		RDB = previousRDB
		VerificationValidMinutes = previousValidMinutes
	})

	return server, client
}

func TestVerificationCodeSharedAcrossRedisClientsAndHashedAtRest(t *testing.T) {
	server, clientA := useVerificationMiniRedis(t)
	clientB := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = clientB.Close() })

	const email = "alice@example.com"
	const code = "1dd2ee"

	// Node A registers the verification code.
	RDB = clientA
	RegisterVerificationCodeWithKey(email, code, EmailVerificationPurpose)

	// Redis must not store the plaintext verification code.
	redisKey := verificationRedisKey(EmailVerificationPurpose, email)
	stored, err := server.Get(redisKey)
	require.NoError(t, err)
	assert.NotEqual(t, code, stored)
	assert.Equal(t, hashVerificationCode(code), stored)
	assert.Equal(t, 10*time.Minute, server.TTL(redisKey))

	// Node B verifies and consumes the same code with an independent Redis client.
	RDB = clientB
	assert.False(t, VerifyCodeWithKey(email, "wrong1", EmailVerificationPurpose))
	assert.False(t, VerifyCodeWithKey(email, "", EmailVerificationPurpose))
	assert.False(t, VerifyCodeWithKey(email, code, PasswordResetPurpose))
	assert.True(t, VerifyCodeWithKey(email, code, EmailVerificationPurpose))

	// DeleteKey removes the code across nodes.
	DeleteKey(email, EmailVerificationPurpose)
	assert.False(t, VerifyCodeWithKey(email, code, EmailVerificationPurpose))
}

func TestVerificationCodeRedisExpiryAndZeroValidity(t *testing.T) {
	server, _ := useVerificationMiniRedis(t)
	const email = "bob@example.com"
	const code = "a1b2c3"

	RegisterVerificationCodeWithKey(email, code, PasswordResetPurpose)
	require.True(t, VerifyCodeWithKey(email, code, PasswordResetPurpose))

	server.FastForward(10*time.Minute + time.Second)
	assert.False(t, VerifyCodeWithKey(email, code, PasswordResetPurpose))
	assert.False(t, ConsumeCodeWithKey(email, code, PasswordResetPurpose))

	// Non-positive validity must never persist a non-expiring key in Redis.
	VerificationValidMinutes = 0
	RegisterVerificationCodeWithKey(email, "never-valid", PasswordResetPurpose)
	assert.False(t, server.Exists(verificationRedisKey(PasswordResetPurpose, email)))
	assert.False(t, VerifyCodeWithKey(email, "never-valid", PasswordResetPurpose))
	assert.False(t, ConsumeCodeWithKey(email, "never-valid", PasswordResetPurpose))
}

func TestConsumeVerificationCodeRedisAtomicSingleUseAndReplacement(t *testing.T) {
	useVerificationMiniRedis(t)
	const email = "carol@example.com"
	const token = "reset-token-123456"

	RegisterVerificationCodeWithKey(email, token, PasswordResetPurpose)

	// Concurrent replay must succeed for exactly one caller.
	const workers = 16
	var succeeded atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			<-start
			if ConsumeCodeWithKey(email, token, PasswordResetPurpose) {
				succeeded.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	assert.Equal(t, int32(1), succeeded.Load())
	assert.False(t, VerifyCodeWithKey(email, token, PasswordResetPurpose))

	// Consuming a stale code must not delete a newer replacement code.
	RegisterVerificationCodeWithKey(email, "old-token", PasswordResetPurpose)
	RegisterVerificationCodeWithKey(email, "new-token", PasswordResetPurpose)
	assert.False(t, ConsumeCodeWithKey(email, "old-token", PasswordResetPurpose))
	assert.True(t, ConsumeCodeWithKey(email, "new-token", PasswordResetPurpose))
	assert.False(t, ConsumeCodeWithKey(email, "new-token", PasswordResetPurpose))
}

func TestVerificationCodeRedisFailureFailsClosed(t *testing.T) {
	server, client := useVerificationMiniRedis(t)
	const email = "dave@example.com"
	const code = "654321"

	// Seed the local memory map with a valid matching code first so any
	// accidental fallback to local memory on Redis errors would be caught.
	RedisEnabled = false
	RDB = nil
	RegisterVerificationCodeWithKey(email, code, EmailVerificationPurpose)
	require.True(t, VerifyCodeWithKey(email, code, EmailVerificationPurpose))
	t.Cleanup(func() {
		verificationMutex.Lock()
		delete(verificationMap, EmailVerificationPurpose+email)
		verificationMutex.Unlock()
	})

	RedisEnabled = true
	RDB = client
	RegisterVerificationCodeWithKey(email, code, EmailVerificationPurpose)
	server.Close()

	assert.False(t, VerifyCodeWithKey(email, code, EmailVerificationPurpose))
	assert.False(t, ConsumeCodeWithKey(email, code, EmailVerificationPurpose))
}

func TestVerificationCodeMemoryFallbackWithoutRedis(t *testing.T) {
	previousRedisEnabled := RedisEnabled
	previousRDB := RDB
	previousValidMinutes := VerificationValidMinutes
	RedisEnabled = false
	RDB = nil
	VerificationValidMinutes = 10
	t.Cleanup(func() {
		DeleteKey("mem@example.com", EmailVerificationPurpose)
		DeleteKey("mem@example.com", PasswordResetPurpose)
		RedisEnabled = previousRedisEnabled
		RDB = previousRDB
		VerificationValidMinutes = previousValidMinutes
	})

	RegisterVerificationCodeWithKey("mem@example.com", "998877", EmailVerificationPurpose)
	assert.True(t, VerifyCodeWithKey("mem@example.com", "998877", EmailVerificationPurpose))
	assert.False(t, VerifyCodeWithKey("mem@example.com", "000000", EmailVerificationPurpose))
	assert.True(t, ConsumeCodeWithKey("mem@example.com", "998877", EmailVerificationPurpose))
	assert.False(t, ConsumeCodeWithKey("mem@example.com", "998877", EmailVerificationPurpose))

	VerificationValidMinutes = 0
	RegisterVerificationCodeWithKey("mem@example.com", "expired", PasswordResetPurpose)
	assert.False(t, VerifyCodeWithKey("mem@example.com", "expired", PasswordResetPurpose))
	assert.False(t, ConsumeCodeWithKey("mem@example.com", "expired", PasswordResetPurpose))
}
