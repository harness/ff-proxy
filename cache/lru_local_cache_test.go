package cache

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLRULocalCacheMaxEntriesEvictsLRU(t *testing.T) {
	c := newLRULocalCache(2, 0, time.Minute, 0, nil)
	c.Set("a", []byte("aa"), 0)
	c.Set("b", []byte("bb"), 0)
	_, ok := c.Get("a")
	require.True(t, ok)
	c.Set("c", []byte("cc"), 0)

	require.Equal(t, 2, c.ItemCount())
	_, ok = c.Get("b")
	require.False(t, ok)
	_, ok = c.Get("a")
	require.True(t, ok)
	_, ok = c.Get("c")
	require.True(t, ok)
}

func TestLRULocalCacheMaxBytesEvictsUntilUnderBudget(t *testing.T) {
	c := newLRULocalCache(0, 300, time.Minute, 0, nil)
	for i := 0; i < 5; i++ {
		c.Set(fmt.Sprintf("k%d", i), make([]byte, 100), 0)
	}
	require.LessOrEqual(t, c.Bytes(), int64(300))
	require.LessOrEqual(t, c.ItemCount(), 2)
	_, ok := c.Get("k4")
	require.True(t, ok)
	_, ok = c.Get("k3")
	require.True(t, ok)
	_, ok = c.Get("k0")
	require.False(t, ok, "oldest entries must be evicted")
}

func TestLRULocalCacheOversizedEntryNotCached(t *testing.T) {
	c := newLRULocalCache(10, 50, time.Minute, 0, nil)
	require.True(t, c.setRetained("big", make([]byte, 10), 0))
	require.False(t, c.setRetained("big", make([]byte, 200), 0))
	require.Equal(t, 0, c.ItemCount(), "oversized replacement must remove the old entry")
	_, ok := c.Get("big")
	require.False(t, ok)

	require.True(t, c.setRetained("small", make([]byte, 10), 0))
	require.Equal(t, 1, c.ItemCount())
}

func TestLRULocalCacheDeleteRemovesEntryAndBytes(t *testing.T) {
	c := newLRULocalCache(10, 0, time.Minute, 0, nil)
	c.Set("a", make([]byte, 100), 0)
	require.Equal(t, 1, c.ItemCount())
	c.Delete("a")
	require.Equal(t, 0, c.ItemCount())
	require.Equal(t, int64(0), c.Bytes())
}

func TestLRULocalCacheJanitorExpiresEntries(t *testing.T) {
	c := newLRULocalCache(10, 0, 20*time.Millisecond, 5*time.Millisecond, nil)
	c.Set("a", []byte("x"), 0)
	require.Eventually(t, func() bool {
		return c.ItemCount() == 0
	}, time.Second, time.Millisecond)
	c.StopJanitor()
	c.StopJanitor()
}

func TestLRULocalCacheReplacementAndTrim(t *testing.T) {
	evicted := make([]string, 0)
	c := newLRULocalCache(2, 250, time.Minute, 0, func(key string) {
		evicted = append(evicted, key)
	})
	c.Set("a", make([]byte, 76), 0)
	c.Set("b", make([]byte, 76), 0)
	c.Set("a", make([]byte, 76), 0)
	c.Set("a", make([]byte, 127), 0)

	require.LessOrEqual(t, c.Bytes(), int64(250))
	require.Contains(t, evicted, "b")
}

func TestLRULocalCacheEvictionCallbackCanReenter(t *testing.T) {
	var c *lruLocalCache
	done := make(chan struct{})
	c = newLRULocalCache(1, 0, time.Minute, 0, func(key string) {
		_, _ = c.Get(key)
		close(done)
	})
	c.Set("a", []byte("a"), 0)
	c.Set("b", []byte("b"), 0)

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("eviction callback deadlocked while re-entering the cache")
	}
}

func TestApproxValueBytes(t *testing.T) {
	require.Equal(t, int64(42), approxValueBytes(memoizeCacheEntry{size: 10}))
	require.Equal(t, int64(256), approxValueBytes(memoizeCacheEntry{}))
	require.Equal(t, int64(27), approxValueBytes([]byte("abc")))
	require.Equal(t, int64(27), approxValueBytes("abc"))
	require.Equal(t, int64(256), approxValueBytes(42))
}

func TestLRULocalCacheTTLExpiresOnGet(t *testing.T) {
	c := newLRULocalCache(10, 0, 20*time.Millisecond, 0, nil)
	c.Set("a", []byte("x"), 0)
	time.Sleep(40 * time.Millisecond)
	_, ok := c.Get("a")
	require.False(t, ok)
	require.Equal(t, 0, c.ItemCount())
}
