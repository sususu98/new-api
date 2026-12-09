package pluginkit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memKVEntry struct {
	val       string
	count     int64
	hash      map[string]float64
	expiresAt time.Time
}

type testMemKVStore struct {
	mu        sync.Mutex
	available bool
	failErr   error
	data      map[string]memKVEntry
}

func newTestMemKVStore() *testMemKVStore {
	return &testMemKVStore{available: true, data: make(map[string]memKVEntry)}
}

func (s *testMemKVStore) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

func (s *testMemKVStore) Get(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return "", false, s.failErr
	}
	e, ok := s.data[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(s.data, key)
		return "", false, nil
	}
	return e.val, true, nil
}

func (s *testMemKVStore) Set(_ context.Context, key string, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return s.failErr
	}
	s.data[key] = memKVEntry{val: value, expiresAt: time.Now().Add(ttl)}
	return nil
}

func (s *testMemKVStore) IncrWindow(_ context.Context, key string, ttl time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return 0, s.failErr
	}
	now := time.Now()
	e, ok := s.data[key]
	if !ok || now.After(e.expiresAt) {
		e = memKVEntry{count: 1, expiresAt: now.Add(ttl)}
	} else {
		e.count++
	}
	s.data[key] = e
	return e.count, nil
}

func (s *testMemKVStore) HSetMax(_ context.Context, key, field string, score float64, ttl time.Duration) (map[string]float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return nil, s.failErr
	}
	now := time.Now()
	e, ok := s.data[key]
	if !ok || now.After(e.expiresAt) || e.hash == nil {
		e = memKVEntry{hash: make(map[string]float64)}
	}
	if prev, exists := e.hash[field]; !exists {
		if len(e.hash) < maxKVHashFields {
			e.hash[field] = score
		}
	} else if score > prev {
		e.hash[field] = score
	}
	e.expiresAt = now.Add(ttl)
	s.data[key] = e
	out := make(map[string]float64, len(e.hash))
	for k, v := range e.hash {
		out[k] = v
	}
	return out, nil
}

func (s *testMemKVStore) HGetAll(_ context.Context, key string) (map[string]float64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return nil, false, s.failErr
	}
	e, ok := s.data[key]
	if !ok || time.Now().After(e.expiresAt) || len(e.hash) == 0 {
		delete(s.data, key)
		return nil, false, nil
	}
	out := make(map[string]float64, len(e.hash))
	for k, v := range e.hash {
		out[k] = v
	}
	return out, true, nil
}

func (s *testMemKVStore) Del(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failErr != nil {
		return s.failErr
	}
	delete(s.data, key)
	return nil
}

func TestUtilsKVNamespaceIsolationGuardrailsAndFailSafe(t *testing.T) {
	store := newTestMemKVStore()
	SetKVStore(store)
	t.Cleanup(func() { SetKVStore(nil) })

	srcA := strings.Replace(transformMeta, `"vendor"`, `"kv-alpha"`, 1) + `
export function ingress(ctx, req) {
  const mode = req.body.mode;
  if (mode === "rw") {
    const ok = utils.kv.set("k1", "alpha-val", 60);
    const got = utils.kv.get("k1");
    const c1 = utils.kv.incrWindow("cnt", 60);
    const c2 = utils.kv.incrWindow("cnt", 60);
    const h1 = utils.kv.hSetMax("scores", "u1", 0.65, 60);
    const h2 = utils.kv.hSetMax("scores", "u1", 0.50, 60);
    const h3 = utils.kv.hSetMax("scores", "u2", 0.88, 60);
    const hg = utils.kv.hGetAll("scores");
    const badKey = utils.kv.set("bad key", "v", 60);
    const nonAsciiKey = utils.kv.set("键", "v", 60);
    const zeroTTL = utils.kv.set("z", "v", 0);
    const fracTTL = utils.kv.set("f", "v", 1.5);
    const hugeTTL = utils.kv.set("huge", "v", 9007199254740991);
    const bigVal = utils.kv.set("big", "x".repeat(20000), 60);
    return { action: "continue", effects: [{ avail: utils.kv.available(), ok, got, c1, c2, h1u1: h1.u1, h2u1: h2.u1, h3u2: h3.u2, hgu1: hg.u1, hgu2: hg.u2, badKey, nonAsciiKey, zeroTTL, fracTTL, hugeTTL, bigVal }] };
  }
  if (mode === "budget") {
    let okCount = 0;
    for (let i = 0; i < 40; i++) {
      if (utils.kv.set("b" + i, "1", 60)) okCount++;
    }
    return { action: "continue", effects: [{ okCount }] };
  }
  return { action: "continue", effects: [{ avail: utils.kv.available(), got: utils.kv.get("k1") }] };
}`

	srcB := strings.ReplaceAll(srcA, "kv-alpha", "kv-beta")

	plugA, err := CompilePlugin(srcA, Options{})
	require.NoError(t, err)
	plugB, err := CompilePlugin(srcB, Options{})
	require.NoError(t, err)

	resA, err := plugA.CallTransform(context.Background(), TransformContext{Stage: "ingress"}, TransformRequest{Body: json.RawMessage(`{"mode":"rw"}`)})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"avail":true,"ok":true,"got":"alpha-val","c1":1,"c2":2,"h1u1":0.65,"h2u1":0.65,"h3u2":0.88,"hgu1":0.65,"hgu2":0.88,"badKey":false,"nonAsciiKey":false,"zeroTTL":false,"fracTTL":false,"hugeTTL":true,"bigVal":false}]`, string(resA.Effects))

	// Plugin B cannot read Plugin A's key (strict per-plugin namespace isolation).
	resB, err := plugB.CallTransform(context.Background(), TransformContext{Stage: "ingress"}, TransformRequest{Body: json.RawMessage(`{"mode":"read"}`)})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"avail":true,"got":null}]`, string(resB.Effects))

	// Per-call op budget caps KV operations at maxKVOpsPerCall (24).
	resBudget, err := plugA.CallTransform(context.Background(), TransformContext{Stage: "ingress"}, TransformRequest{Body: json.RawMessage(`{"mode":"budget"}`)})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"okCount":24}]`, string(resBudget.Effects))

	// Store errors fail safe (return null/false, never throw).
	store.mu.Lock()
	store.failErr = errors.New("redis down")
	store.mu.Unlock()
	resErr, err := plugA.CallTransform(context.Background(), TransformContext{Stage: "ingress"}, TransformRequest{Body: json.RawMessage(`{"mode":"read"}`)})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"avail":true,"got":null}]`, string(resErr.Effects))

	// Disabled store reports available=false.
	SetKVStore(nil)
	resOff, err := plugA.CallTransform(context.Background(), TransformContext{Stage: "ingress"}, TransformRequest{Body: json.RawMessage(`{"mode":"read"}`)})
	require.NoError(t, err)
	assert.JSONEq(t, `[{"avail":false,"got":null}]`, string(resOff.Effects))
}
