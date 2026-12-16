package cache

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	jsoniter "github.com/json-iterator/go"
	gocache "github.com/patrickmn/go-cache"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockInternalCache struct {
	data map[string]interface{}
}

func (m *mockInternalCache) Get(key string) (interface{}, bool) {
	v, ok := m.data[key]
	return v, ok
}

func (m *mockInternalCache) Set(key string, v interface{}, d time.Duration) {
	m.data[key] = v
}

type mockMetrics struct {
	cacheMarshal        int
	cacheUnmarshal      int
	localCacheUnmarshal int
	localCacheHit       int
}

func (m *mockMetrics) cacheMarshalInc() {
	m.cacheMarshal++
}

func (m *mockMetrics) cacheMissInc() {
	m.cacheUnmarshal++
}

func (m *mockMetrics) cacheHitWithUnmarshalInc() {
	m.localCacheUnmarshal++
}

func (m *mockMetrics) cacheHitInc() {
	m.localCacheHit++
}

func TestNewMemoizeMetrics(t *testing.T) {
	// Just testing it doesn't panic when we call MustRegister
	_ = NewMemoizeMetrics("", prometheus.NewRegistry())
}

func TestMemoizeCache_makeMarshalFunc(t *testing.T) {
	mockMetrics := &mockMetrics{}

	c := NewMemoizeCache(nil, 1*time.Minute, 1*time.Minute, mockMetrics)

	mc, ok := c.(memoizeCache)
	assert.True(t, ok)

	marshal := mc.makeMarshalFunc(gocache.New(1*time.Minute, 1*time.Minute))

	m := map[string]string{
		"hello": "world",
	}

	b, err := marshal(m)
	assert.Nil(t, err)

	assert.Equal(t, b, mustMarshal(m))
	assert.Equal(t, 1, mockMetrics.cacheMarshal)
}

func TestMemoizeCache_makeUnmarshalFunc(t *testing.T) {
	type mocks struct {
		metrics       *mockMetrics
		internalCache *mockInternalCache
	}

	type cacheData struct {
		value map[string]string
	}

	type results struct {
		cacheUnmarshal      int
		localCacheUnmarshal int
		localCacheHit       int
	}

	testCases := map[string]struct {
		mocks     mocks
		cacheData cacheData
		shouldErr bool

		thing    interface{}
		expected results
	}{
		"Given my internal cache has the thing": {
			mocks: mocks{
				metrics:       &mockMetrics{},
				internalCache: &mockInternalCache{data: make(map[string]interface{})},
			},
			cacheData: cacheData{
				value: map[string]string{
					"hello": "world",
				},
			},
			shouldErr: false,

			thing: map[string]string{
				"hello": "world",
			},

			expected: results{
				cacheUnmarshal:      0,
				localCacheUnmarshal: 0,
				localCacheHit:       1,
			},
		},
		"Given I have an empty internal cache": {
			mocks: mocks{
				metrics:       &mockMetrics{},
				internalCache: &mockInternalCache{data: make(map[string]interface{})},
			},
			cacheData: cacheData{},
			shouldErr: false,

			thing: map[string]string{"thing": "foo"},

			expected: results{
				cacheUnmarshal:      1,
				localCacheUnmarshal: 0,
				localCacheHit:       0,
			},
		},
	}

	for desc, tc := range testCases {
		desc := desc
		tc := tc

		t.Run(desc, func(t *testing.T) {
			c := memoizeCache{
				Cache:   setupTestKeyValCache(),
				metrics: tc.mocks.metrics,
			}

			if tc.cacheData.value != nil {
				// Prime the cache
				mFn := c.makeMarshalFunc(tc.mocks.internalCache)
				_, err := mFn(tc.cacheData.value)
				assert.Nil(t, err)

			}

			unmarshal := c.makeUnmarshalFunc(tc.mocks.internalCache)

			actual := map[string]string{}
			err := unmarshal(mustMarshal(tc.thing), &actual)
			assert.Nil(t, err)

			assert.Equal(t, tc.expected.localCacheUnmarshal, tc.mocks.metrics.localCacheUnmarshal)
			assert.Equal(t, tc.expected.localCacheHit, tc.mocks.metrics.localCacheHit)
			assert.Equal(t, tc.expected.cacheUnmarshal, tc.mocks.metrics.cacheUnmarshal)
		})
	}
}

func TestMemoizeCacheMarshalAndUnmarshalErrors(t *testing.T) {
	c := memoizeCache{Cache: setupTestKeyValCache(), metrics: &mockMetrics{}}
	_, err := c.makeMarshalFunc(gocache.New(time.Minute, 0))(make(chan int))
	assert.Error(t, err)

	var output map[string]string
	err = c.makeUnmarshalFunc(&mockInternalCache{data: map[string]interface{}{}})([]byte("{"), &output)
	assert.Error(t, err)

	local := &mockInternalCache{data: map[string]interface{}{}}
	encoded, marshalErr := c.makeMarshalFunc(local)(map[string]string{"hello": "world"})
	assert.NoError(t, marshalErr)
	for key := range local.data {
		local.data[key] = "unexpected entry"
	}
	err = c.makeUnmarshalFunc(local)(encoded, &output)
	assert.ErrorContains(t, err, "unexpected type")
}

func TestMemoizeCacheUnmarshalNonPointerDestination(t *testing.T) {
	metrics := &mockMetrics{}
	c := memoizeCache{Cache: setupTestKeyValCache(), metrics: metrics}
	local := &mockInternalCache{data: map[string]interface{}{}}
	encoded, err := c.makeMarshalFunc(local)(map[string]string{"hello": "world"})
	assert.NoError(t, err)
	destination := map[string]string{"unchanged": "value"}

	assert.NoError(t, c.makeUnmarshalFunc(local)(encoded, destination))
	assert.Equal(t, map[string]string{"unchanged": "value"}, destination)
	assert.Equal(t, 1, metrics.localCacheUnmarshal)
}

func TestMemoizeCacheMaxLocalEntries(t *testing.T) {
	c := NewMemoizeCache(nil, time.Minute, 0, nil, WithMaxLocalEntries(2))
	mc := c.(memoizeCache)
	marshal := mc.makeMarshalFunc(mc.localCache)

	for i := 0; i < 10; i++ {
		_, err := marshal(map[string]string{"version": fmt.Sprintf("%d", i)})
		assert.NoError(t, err)
	}
	lru := mc.localCache.(*lruLocalCache)
	assert.LessOrEqual(t, lru.ItemCount(), 2)
}

func TestMemoizeCacheMaxLocalBytes(t *testing.T) {
	c := NewMemoizeCache(nil, time.Minute, 0, nil, WithMaxLocalBytes(400))
	mc := c.(memoizeCache)
	marshal := mc.makeMarshalFunc(mc.localCache)

	for i := 0; i < 10; i++ {
		_, err := marshal(map[string]string{"payload": strings.Repeat("x", 100), "version": fmt.Sprintf("%d", i)})
		assert.NoError(t, err)
	}
	lru := mc.localCache.(*lruLocalCache)
	assert.LessOrEqual(t, lru.Bytes(), int64(400))
	assert.LessOrEqual(t, lru.ItemCount(), 2)
}

func TestMemoizeCacheCappedEntryRoundTrip(t *testing.T) {
	metrics := &mockMetrics{}
	c := NewMemoizeCache(nil, time.Minute, 0, metrics, WithMaxLocalBytes(1024))
	mc := c.(memoizeCache)
	input := map[string]string{"hello": "world"}
	encoded, err := mc.makeMarshalFunc(mc.localCache)(input)
	require.NoError(t, err)

	var output map[string]string
	require.NoError(t, mc.makeUnmarshalFunc(mc.localCache)(encoded, &output))
	require.Equal(t, input, output)
	require.Equal(t, 1, metrics.localCacheHit, "round trip must use the cached entry")
}

func TestMemoizeCacheCloseStopsJanitor(t *testing.T) {
	c := NewMemoizeCache(nil, 20*time.Millisecond, 5*time.Millisecond, nil, WithMaxLocalEntries(1))
	mc := c.(memoizeCache)
	wrapped := NewMetricsCache("close", prometheus.NewRegistry(), c)
	require.NoError(t, wrapped.Close())

	mc.localCache.Set("after-close", memoizeCacheEntry{value: "value", size: 1}, 0)
	time.Sleep(40 * time.Millisecond)
	require.Equal(t, 1, mc.localCache.(*lruLocalCache).ItemCount())
	require.NoError(t, wrapped.Close(), "close must be idempotent")

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- wrapped.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}

func TestMemoizeCacheChurnBoundedMemory(t *testing.T) {
	if testing.Short() || os.Getenv("FF_PROXY_RUN_LOAD_TESTS") != "1" {
		t.Skip("set FF_PROXY_RUN_LOAD_TESTS=1 to run the 17 MiB collection churn test")
	}

	c := NewMemoizeCache(nil, time.Minute, 0, nil, WithMaxLocalBytes(64<<20))
	mc := c.(memoizeCache)
	marshal := mc.makeMarshalFunc(mc.localCache)
	payload := strings.Repeat("x", 17<<20)
	for version := 0; version < 180; version++ {
		_, err := marshal(map[string]string{
			"payload": payload,
			"version": fmt.Sprintf("%d", version),
		})
		assert.NoError(t, err)
	}

	lru := mc.localCache.(*lruLocalCache)
	assert.LessOrEqual(t, lru.Bytes(), int64(64<<20))
	assert.LessOrEqual(t, lru.ItemCount(), 3)
}

func mustMarshal(v interface{}) []byte {
	b, err := jsoniter.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func setupTestKeyValCache() *KeyValCache {
	mr, err := miniredis.Run()
	if err != nil {
		panic(err)
	}

	redisClient := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})

	k := &KeyValCache{
		ttl:         0,
		localCache:  nil,
		marshalFn:   jsoniter.Marshal,
		unmarshalFn: jsoniter.Unmarshal,
		redisClient: redisClient,
	}

	return k
}
