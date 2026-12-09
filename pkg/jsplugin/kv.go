package jsplugin

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

const (
	pluginKVRedisPrefix = "plugin_kv:"
	pluginKVMaxFields   = 64
)

var pluginKVIncrWindowScript = redis.NewScript(`
local v = redis.call('INCR', KEYS[1])
if v == 1 or redis.call('PTTL', KEYS[1]) < 0 then
	redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return v
`)

var pluginKVHSetMaxScript = redis.NewScript(`
local cur = redis.call('HGET', KEYS[1], ARGV[1])
local nextVal = tonumber(ARGV[2])
if cur then
	if tonumber(cur) < nextVal then
		redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
	end
elseif redis.call('HLEN', KEYS[1]) < tonumber(ARGV[4]) then
	redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
end
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return redis.call('HGETALL', KEYS[1])
`)

type redisKVStore struct{}

func (redisKVStore) Available() bool {
	return common.RedisEnabled && common.RDB != nil
}

func (redisKVStore) Get(ctx context.Context, key string) (string, bool, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return "", false, nil
	}
	val, err := common.RDB.Get(ctx, pluginKVRedisPrefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (redisKVStore) Set(ctx context.Context, key string, value string, ttl time.Duration) error {
	if !common.RedisEnabled || common.RDB == nil {
		return errors.New("redis unavailable")
	}
	return common.RDB.Set(ctx, pluginKVRedisPrefix+key, value, ttl).Err()
}

func (redisKVStore) IncrWindow(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return 0, errors.New("redis unavailable")
	}
	res, err := pluginKVIncrWindowScript.Run(ctx, common.RDB, []string{pluginKVRedisPrefix + key}, ttl.Milliseconds()).Int64()
	if err != nil {
		return 0, err
	}
	return res, nil
}

func (redisKVStore) HSetMax(ctx context.Context, key, field string, score float64, ttl time.Duration) (map[string]float64, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return nil, errors.New("redis unavailable")
	}
	raw, err := pluginKVHSetMaxScript.Run(
		ctx,
		common.RDB,
		[]string{pluginKVRedisPrefix + key},
		field,
		strconv.FormatFloat(score, 'f', -1, 64),
		ttl.Milliseconds(),
		pluginKVMaxFields,
	).Slice()
	if err != nil {
		return nil, err
	}
	out := make(map[string]float64, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		k, ok1 := raw[i].(string)
		vs, ok2 := raw[i+1].(string)
		if !ok1 || !ok2 {
			continue
		}
		f, parseErr := strconv.ParseFloat(vs, 64)
		if parseErr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		out[k] = f
	}
	return out, nil
}

func (redisKVStore) HGetAll(ctx context.Context, key string) (map[string]float64, bool, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return nil, false, nil
	}
	raw, err := common.RDB.HGetAll(ctx, pluginKVRedisPrefix+key).Result()
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 {
		return nil, false, nil
	}
	out := make(map[string]float64, len(raw))
	for k, vs := range raw {
		f, parseErr := strconv.ParseFloat(vs, 64)
		if parseErr != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		out[k] = f
	}
	if len(out) == 0 {
		return nil, false, nil
	}
	return out, true, nil
}

func (redisKVStore) Del(ctx context.Context, key string) error {
	if !common.RedisEnabled || common.RDB == nil {
		return errors.New("redis unavailable")
	}
	return common.RDB.Del(ctx, pluginKVRedisPrefix+key).Err()
}
