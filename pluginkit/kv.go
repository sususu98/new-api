package pluginkit

import (
	"context"
	"math"
	"time"

	"github.com/MoeForge/moejs"
)

// KVStore is an optional host-provided shared key-value store (for example
// backed by Redis in a multi-node deployment) exposed to plugins via utils.kv.
// Implementations should be safe for concurrent use and honor ctx deadlines.
type KVStore interface {
	// Available reports whether the backing store is currently configured and
	// enabled on this host.
	Available() bool
	// Get returns (value, true, nil) when key exists, ("", false, nil) on miss.
	Get(ctx context.Context, key string) (string, bool, error)
	// Set stores value under key with the given TTL.
	Set(ctx context.Context, key string, value string, ttl time.Duration) error
	// IncrWindow atomically increments key within a fixed TTL window and returns
	// the new counter value (>= 1).
	IncrWindow(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// HSetMax atomically sets hash field to max(existing, score), refreshes TTL,
	// caps hash cardinality (max 64 fields), and returns all field->score entries.
	HSetMax(ctx context.Context, key, field string, score float64, ttl time.Duration) (map[string]float64, error)
	// HGetAll returns all field->score entries stored in a hash key.
	HGetAll(ctx context.Context, key string) (map[string]float64, bool, error)
	// Del removes key on a best-effort basis.
	Del(ctx context.Context, key string) error
}

const (
	maxKVKeyBytes   = 256
	maxKVValueBytes = 16 << 10
	maxKVHashFields = 64
	minKVTTLSeconds = int64(1)
	maxKVTTLSeconds = int64(30 * 24 * 60 * 60)
	maxKVOpsPerCall = 24
	kvOpTimeout     = 50 * time.Millisecond
)

func validKVToken(raw string) bool {
	if raw == "" || len(raw) > maxKVKeyBytes {
		return false
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch <= 0x20 || ch >= 0x7f {
			return false
		}
	}
	return true
}

func (c *runtimeCall) kvNamespaceKey(rawKey string) (string, bool) {
	if c == nil || c.engine == nil || c.engine.key == "" {
		return "", false
	}
	if !validKVToken(rawKey) {
		return "", false
	}
	return c.engine.key + ":" + rawKey, true
}

func (c *runtimeCall) kvStoreAndContext() (KVStore, context.Context, context.CancelFunc) {
	if c == nil || c.kvOps >= maxKVOpsPerCall {
		return nil, nil, nil
	}
	store := hostConfig().KV
	if store == nil || !store.Available() {
		return nil, nil, nil
	}
	c.kvOps++
	baseCtx := c.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	opCtx, cancel := context.WithTimeout(baseCtx, kvOpTimeout)
	return store, opCtx, cancel
}

func clampKVTTL(seconds int64) (time.Duration, bool) {
	if seconds < minKVTTLSeconds {
		return 0, false
	}
	if seconds > maxKVTTLSeconds {
		seconds = maxKVTTLSeconds
	}
	return time.Duration(seconds) * time.Second, true
}

func floatMapToJSObject(r *moejs.Realm, entries map[string]float64) (moejs.Value, error) {
	members := make([]jsMember, 0, min(len(entries), maxKVHashFields))
	for k, v := range entries {
		if len(members) >= maxKVHashFields {
			break
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		members = append(members, jsMember{name: k, value: moejs.Number(v)})
	}
	return plainObject(r, members...)
}

func injectKVNamespace(runtime *moejs.Runtime, r *moejs.Realm, currentCall func() *runtimeCall) (moejs.Value, error) {
	return namespaceObject(r, map[string]moejs.Value{
		"available": runtime.Function("available", 0, func(*moejs.Realm, moejs.Value, []moejs.Value) (moejs.Value, error) {
			store := hostConfig().KV
			return moejs.Bool(store != nil && store.Available()), nil
		}),
		"get": runtime.Function("get", 1, func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			call := currentCall()
			if call == nil {
				return moejs.Null(), nil
			}
			key, err := stringValue(r, moejs.Arg(args, 0))
			if err != nil {
				return moejs.Null(), nil
			}
			fullKey, ok := call.kvNamespaceKey(key)
			if !ok {
				return moejs.Null(), nil
			}
			store, opCtx, cancel := call.kvStoreAndContext()
			if store == nil {
				return moejs.Null(), nil
			}
			defer cancel()
			val, found, err := store.Get(opCtx, fullKey)
			if err != nil || !found || len(val) > maxKVValueBytes {
				return moejs.Null(), nil
			}
			return moejs.String(val), nil
		}),
		"set": runtime.Function("set", 3, func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			call := currentCall()
			if call == nil {
				return moejs.Bool(false), nil
			}
			key, err := stringValue(r, moejs.Arg(args, 0))
			if err != nil {
				return moejs.Bool(false), nil
			}
			val, err := stringValue(r, moejs.Arg(args, 1))
			if err != nil || len(val) > maxKVValueBytes {
				return moejs.Bool(false), nil
			}
			ttlSec, err := int64Value(r, moejs.Arg(args, 2))
			if err != nil {
				return moejs.Bool(false), nil
			}
			ttl, ok := clampKVTTL(ttlSec)
			if !ok {
				return moejs.Bool(false), nil
			}
			fullKey, ok := call.kvNamespaceKey(key)
			if !ok {
				return moejs.Bool(false), nil
			}
			store, opCtx, cancel := call.kvStoreAndContext()
			if store == nil {
				return moejs.Bool(false), nil
			}
			defer cancel()
			if err := store.Set(opCtx, fullKey, val, ttl); err != nil {
				return moejs.Bool(false), nil
			}
			return moejs.Bool(true), nil
		}),
		"incrWindow": runtime.Function("incrWindow", 2, func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			call := currentCall()
			if call == nil {
				return moejs.Null(), nil
			}
			key, err := stringValue(r, moejs.Arg(args, 0))
			if err != nil {
				return moejs.Null(), nil
			}
			ttlSec, err := int64Value(r, moejs.Arg(args, 1))
			if err != nil {
				return moejs.Null(), nil
			}
			ttl, ok := clampKVTTL(ttlSec)
			if !ok {
				return moejs.Null(), nil
			}
			fullKey, ok := call.kvNamespaceKey(key)
			if !ok {
				return moejs.Null(), nil
			}
			store, opCtx, cancel := call.kvStoreAndContext()
			if store == nil {
				return moejs.Null(), nil
			}
			defer cancel()
			count, err := store.IncrWindow(opCtx, fullKey, ttl)
			if err != nil || count < 0 {
				return moejs.Null(), nil
			}
			return moejs.Int(count), nil
		}),
		"hSetMax": runtime.Function("hSetMax", 4, func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			call := currentCall()
			if call == nil {
				return moejs.Null(), nil
			}
			key, err := stringValue(r, moejs.Arg(args, 0))
			if err != nil {
				return moejs.Null(), nil
			}
			field, err := stringValue(r, moejs.Arg(args, 1))
			if err != nil || !validKVToken(field) {
				return moejs.Null(), nil
			}
			score, err := r.ToNumber(moejs.Arg(args, 2))
			if err != nil || math.IsNaN(score) || math.IsInf(score, 0) {
				return moejs.Null(), nil
			}
			ttlSec, err := int64Value(r, moejs.Arg(args, 3))
			if err != nil {
				return moejs.Null(), nil
			}
			ttl, ok := clampKVTTL(ttlSec)
			if !ok {
				return moejs.Null(), nil
			}
			fullKey, ok := call.kvNamespaceKey(key)
			if !ok {
				return moejs.Null(), nil
			}
			store, opCtx, cancel := call.kvStoreAndContext()
			if store == nil {
				return moejs.Null(), nil
			}
			defer cancel()
			entries, err := store.HSetMax(opCtx, fullKey, field, score, ttl)
			if err != nil || entries == nil {
				return moejs.Null(), nil
			}
			return floatMapToJSObject(r, entries)
		}),
		"hGetAll": runtime.Function("hGetAll", 1, func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			call := currentCall()
			if call == nil {
				return moejs.Null(), nil
			}
			key, err := stringValue(r, moejs.Arg(args, 0))
			if err != nil {
				return moejs.Null(), nil
			}
			fullKey, ok := call.kvNamespaceKey(key)
			if !ok {
				return moejs.Null(), nil
			}
			store, opCtx, cancel := call.kvStoreAndContext()
			if store == nil {
				return moejs.Null(), nil
			}
			defer cancel()
			entries, found, err := store.HGetAll(opCtx, fullKey)
			if err != nil || !found || len(entries) == 0 {
				return moejs.Null(), nil
			}
			return floatMapToJSObject(r, entries)
		}),
		"del": runtime.Function("del", 1, func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			call := currentCall()
			if call == nil {
				return moejs.Bool(false), nil
			}
			key, err := stringValue(r, moejs.Arg(args, 0))
			if err != nil {
				return moejs.Bool(false), nil
			}
			fullKey, ok := call.kvNamespaceKey(key)
			if !ok {
				return moejs.Bool(false), nil
			}
			store, opCtx, cancel := call.kvStoreAndContext()
			if store == nil {
				return moejs.Bool(false), nil
			}
			defer cancel()
			if err := store.Del(opCtx, fullKey); err != nil {
				return moejs.Bool(false), nil
			}
			return moejs.Bool(true), nil
		}),
	})
}

func int64Value(r *moejs.Realm, v moejs.Value) (int64, error) {
	n, err := r.ToNumber(v)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < -9007199254740991 || n > 9007199254740991 {
		return 0, r.RangeError("invalid integer value")
	}
	return int64(n), nil
}
