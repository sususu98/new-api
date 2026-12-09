package jsplugin

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedisKVStoreLuaScriptsWithMiniredis(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	origRDB := common.RDB
	origEnabled := common.RedisEnabled
	common.RDB = rdb
	common.RedisEnabled = true
	t.Cleanup(func() {
		common.RDB = origRDB
		common.RedisEnabled = origEnabled
	})

	store := redisKVStore{}
	ctx := context.Background()
	require.True(t, store.Available())

	// Get / Set / Del with plugin_kv: prefix
	require.NoError(t, store.Set(ctx, "jev-moderation:k1", "v1", 30*time.Second))
	val, found, err := store.Get(ctx, "jev-moderation:k1")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "v1", val)
	assert.True(t, mr.Exists("plugin_kv:jev-moderation:k1"))

	require.NoError(t, store.Del(ctx, "jev-moderation:k1"))
	_, found, err = store.Get(ctx, "jev-moderation:k1")
	require.NoError(t, err)
	assert.False(t, found)

	// Atomic IncrWindow Lua script (INCR + PEXPIRE)
	c1, err := store.IncrWindow(ctx, "jev-moderation:rl:ep1:1", 60*time.Second)
	require.NoError(t, err)
	c2, err := store.IncrWindow(ctx, "jev-moderation:rl:ep1:1", 60*time.Second)
	require.NoError(t, err)
	assert.Equal(t, int64(1), c1)
	assert.Equal(t, int64(2), c2)
	assert.Greater(t, mr.TTL("plugin_kv:jev-moderation:rl:ep1:1"), time.Duration(0))

	// Atomic HSetMax Lua script: keeps max score per field, caps at 64 fields, sets TTL
	m1, err := store.HSetMax(ctx, "jev-moderation:st:s1:nsfw", "u1", 0.72, 60*time.Second)
	require.NoError(t, err)
	assert.InDelta(t, 0.72, m1["u1"], 1e-9)

	// Lower score must NOT overwrite higher score
	m2, err := store.HSetMax(ctx, "jev-moderation:st:s1:nsfw", "u1", 0.50, 60*time.Second)
	require.NoError(t, err)
	assert.InDelta(t, 0.72, m2["u1"], 1e-9)

	// Distinct user adds second entry atomically
	m3, err := store.HSetMax(ctx, "jev-moderation:st:s1:nsfw", "u2", 0.88, 60*time.Second)
	require.NoError(t, err)
	assert.Len(t, m3, 2)
	assert.InDelta(t, 0.88, m3["u2"], 1e-9)
	assert.Greater(t, mr.TTL("plugin_kv:jev-moderation:st:s1:nsfw"), time.Duration(0))

	// HGetAll reads back persisted scores
	gotAll, found, err := store.HGetAll(ctx, "jev-moderation:st:s1:nsfw")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Len(t, gotAll, 2)

	// Cardinality cap: inserting 70 distinct fields caps hash at 64
	for i := 0; i < 70; i++ {
		_, err = store.HSetMax(ctx, "jev-moderation:cap:hash", fmt.Sprintf("u%d", i), 0.9, 60*time.Second)
		require.NoError(t, err)
	}
	capped, found, err := store.HGetAll(ctx, "jev-moderation:cap:hash")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Len(t, capped, pluginKVMaxFields)

	// Disabled Redis reports Available() == false
	common.RedisEnabled = false
	assert.False(t, store.Available())
}
