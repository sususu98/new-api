package common

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

type verificationValue struct {
	code string
	time time.Time
}

const (
	EmailVerificationPurpose = "v"
	PasswordResetPurpose     = "r"

	verificationRedisKeyPrefix = "verification:v1:"
	verificationRedisTimeout   = 5 * time.Second
)

// Atomically compare the stored SHA-256 digest and delete the key so concurrent
// requests cannot replay a single-use verification or password-reset token.
const redisConsumeVerificationScript = `
local stored = redis.call('GET', KEYS[1])
if not stored or stored ~= ARGV[1] then
  return 0
end
redis.call('DEL', KEYS[1])
return 1
`

var verificationMutex sync.Mutex
var verificationMap map[string]verificationValue
var verificationMapMaxSize = 10
var VerificationValidMinutes = 10

func GenerateVerificationCode(length int) string {
	code := uuid.New().String()
	code = strings.Replace(code, "-", "", -1)
	if length == 0 {
		return code
	}
	return code[:length]
}

func useVerificationRedis() bool {
	return RedisEnabled && RDB != nil
}

func verificationRedisKey(purpose string, key string) string {
	return verificationRedisKeyPrefix + purpose + ":" + key
}

func hashVerificationCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func RegisterVerificationCodeWithKey(key string, code string, purpose string) {
	if useVerificationRedis() {
		ctx, cancel := context.WithTimeout(context.Background(), verificationRedisTimeout)
		defer cancel()
		redisKey := verificationRedisKey(purpose, key)
		if VerificationValidMinutes <= 0 {
			if err := RDB.Del(ctx, redisKey).Err(); err != nil {
				SysError(LogText("failed to clear verification code in Redis: %v", err))
			}
			return
		}
		ttl := time.Duration(VerificationValidMinutes) * time.Minute
		if err := RDB.Set(ctx, redisKey, hashVerificationCode(code), ttl).Err(); err != nil {
			SysError(LogText("failed to store verification code in Redis: %v", err))
		}
		return
	}

	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap[purpose+key] = verificationValue{
		code: hashVerificationCode(code),
		time: time.Now(),
	}
	if len(verificationMap) > verificationMapMaxSize {
		removeExpiredPairs()
	}
}

func VerifyCodeWithKey(key string, code string, purpose string) bool {
	if code == "" || VerificationValidMinutes <= 0 {
		return false
	}
	digest := hashVerificationCode(code)

	if useVerificationRedis() {
		ctx, cancel := context.WithTimeout(context.Background(), verificationRedisTimeout)
		defer cancel()
		stored, err := RDB.Get(ctx, verificationRedisKey(purpose, key)).Result()
		if err != nil {
			if !errors.Is(err, redis.Nil) {
				SysError(LogText("failed to read verification code from Redis: %v", err))
			}
			return false
		}
		return subtle.ConstantTimeCompare([]byte(digest), []byte(stored)) == 1
	}

	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	value, okay := verificationMap[purpose+key]
	now := time.Now()
	if !okay || int(now.Sub(value.time).Seconds()) >= VerificationValidMinutes*60 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(digest), []byte(value.code)) == 1
}

// ConsumeCodeWithKey atomically verifies and removes a single-use code so
// concurrent requests cannot replay the same token.
func ConsumeCodeWithKey(key string, code string, purpose string) bool {
	if code == "" || VerificationValidMinutes <= 0 {
		return false
	}
	digest := hashVerificationCode(code)

	if useVerificationRedis() {
		ctx, cancel := context.WithTimeout(context.Background(), verificationRedisTimeout)
		defer cancel()
		result, err := RDB.Eval(ctx, redisConsumeVerificationScript, []string{verificationRedisKey(purpose, key)}, digest).Int()
		if err != nil {
			SysError(LogText("failed to consume verification code in Redis: %v", err))
			return false
		}
		return result == 1
	}

	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	mapKey := purpose + key
	value, okay := verificationMap[mapKey]
	now := time.Now()
	if !okay || int(now.Sub(value.time).Seconds()) >= VerificationValidMinutes*60 {
		if okay {
			delete(verificationMap, mapKey)
		}
		return false
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(value.code)) != 1 {
		return false
	}
	delete(verificationMap, mapKey)
	return true
}

func DeleteKey(key string, purpose string) {
	if useVerificationRedis() {
		ctx, cancel := context.WithTimeout(context.Background(), verificationRedisTimeout)
		defer cancel()
		if err := RDB.Del(ctx, verificationRedisKey(purpose, key)).Err(); err != nil {
			SysError(LogText("failed to delete verification code in Redis: %v", err))
		}
	}

	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	delete(verificationMap, purpose+key)
}

// no lock inside, so the caller must lock the verificationMap before calling!
func removeExpiredPairs() {
	now := time.Now()
	for key := range verificationMap {
		if int(now.Sub(verificationMap[key].time).Seconds()) >= VerificationValidMinutes*60 {
			delete(verificationMap, key)
		}
	}
}

func init() {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap = make(map[string]verificationValue)
}
