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
}

func TestLRULocalCacheOversizedEntryNotCached(t *testing.T) {
	c := newLRULocalCache(10, 50, time.Minute, 0, nil)
	require.False(t, c.setRetained("big", make([]byte, 200), 0))
	require.Equal(t, 0, c.ItemCount())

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

func TestLRULocalCacheTTLExpiresOnGet(t *testing.T) {
	c := newLRULocalCache(10, 0, 20*time.Millisecond, 0, nil)
	c.Set("a", []byte("x"), 0)
	time.Sleep(40 * time.Millisecond)
	_, ok := c.Get("a")
	require.False(t, ok)
	require.Equal(t, 0, c.ItemCount())
}
