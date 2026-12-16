package cache

import (
	"container/list"
	"sync"
	"time"
)

// lruLocalCache provides TTL and LRU eviction with optional entry and byte caps.
type lruLocalCache struct {
	ttl        time.Duration
	maxEntries int
	maxBytes   int64
	onEvict    func(key string)

	mu    sync.Mutex
	ttls  map[string]time.Time
	items map[string]*list.Element
	lru   *list.List
	bytes int64

	stopJanitor chan struct{}
	stopOnce    sync.Once
}

type lruEntry struct {
	key   string
	value interface{}
	size  int64
}

func newLRULocalCache(maxEntries int, maxBytes int64, ttl, cleanupInterval time.Duration, onEvict func(string)) *lruLocalCache {
	c := &lruLocalCache{
		ttl:         ttl,
		maxEntries:  maxEntries,
		maxBytes:    maxBytes,
		onEvict:     onEvict,
		ttls:        make(map[string]time.Time),
		items:       make(map[string]*list.Element),
		lru:         list.New(),
		stopJanitor: make(chan struct{}),
	}
	if cleanupInterval > 0 {
		go c.runJanitor(cleanupInterval)
	}
	return c
}

func (c *lruLocalCache) runJanitor(interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			c.DeleteExpired()
		case <-c.stopJanitor:
			return
		}
	}
}

func (c *lruLocalCache) StopJanitor() {
	c.stopOnce.Do(func() {
		close(c.stopJanitor)
	})
}

func (c *lruLocalCache) DeleteExpired() {
	c.mu.Lock()
	now := time.Now()
	evicted := make([]string, 0)
	for key, exp := range c.ttls {
		if now.After(exp) {
			if node, ok := c.items[key]; ok {
				evicted = append(evicted, c.removeLocked(node))
			}
		}
	}
	c.mu.Unlock()
	c.notify(evicted)
}

func (c *lruLocalCache) Get(key string) (interface{}, bool) {
	c.mu.Lock()
	evicted := ""
	defer func() {
		c.mu.Unlock()
		if evicted != "" {
			c.notify([]string{evicted})
		}
	}()

	node, ok := c.items[key]
	if !ok {
		return nil, false
	}
	ent := node.Value.(lruEntry)
	exp, ok := c.ttls[key]
	if !ok || time.Now().After(exp) {
		evicted = c.removeLocked(node)
		return nil, false
	}
	c.lru.MoveToFront(node)
	return ent.value, true
}

func (c *lruLocalCache) Set(key string, value interface{}, d time.Duration) {
	_ = c.setRetained(key, value, d)
}

// setRetained stores value when it fits the configured caps.
func (c *lruLocalCache) setRetained(key string, value interface{}, d time.Duration) bool {
	size := approxValueBytes(value)
	c.mu.Lock()
	evicted := make([]string, 0)
	defer func() {
		c.mu.Unlock()
		c.notify(evicted)
	}()

	if c.maxBytes > 0 && size > c.maxBytes {
		if node, ok := c.items[key]; ok {
			evicted = append(evicted, c.removeLocked(node))
		}
		return false
	}

	ttl := d
	if ttl <= 0 {
		ttl = c.ttl
	}
	if ttl <= 0 {
		ttl = time.Minute
	}

	if node, ok := c.items[key]; ok {
		old := node.Value.(lruEntry)
		c.bytes -= old.size
		node.Value = lruEntry{key: key, value: value, size: size}
		c.bytes += size
		c.lru.MoveToFront(node)
		c.ttls[key] = time.Now().Add(ttl)
		evicted = append(evicted, c.trimLocked()...)
		return true
	}

	for c.cannotFit(size) && c.lru.Len() > 0 {
		evicted = append(evicted, c.removeLocked(c.lru.Back()))
	}
	if c.cannotFit(size) {
		return false
	}

	ptr := c.lru.PushFront(lruEntry{key: key, value: value, size: size})
	c.items[key] = ptr
	c.ttls[key] = time.Now().Add(ttl)
	c.bytes += size
	return true
}

func (c *lruLocalCache) Delete(key string) {
	c.mu.Lock()
	evicted := ""
	if node, ok := c.items[key]; ok {
		evicted = c.removeLocked(node)
	}
	c.mu.Unlock()
	if evicted != "" {
		c.notify([]string{evicted})
	}
}

func (c *lruLocalCache) ItemCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

func (c *lruLocalCache) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes
}

func (c *lruLocalCache) cannotFit(incoming int64) bool {
	if c.maxEntries > 0 && c.lru.Len() >= c.maxEntries {
		return true
	}
	if c.maxBytes > 0 && c.bytes+incoming > c.maxBytes {
		return true
	}
	return false
}

func (c *lruLocalCache) trimLocked() []string {
	evicted := make([]string, 0)
	for c.maxEntries > 0 && c.lru.Len() > c.maxEntries {
		evicted = append(evicted, c.removeLocked(c.lru.Back()))
	}
	for c.maxBytes > 0 && c.bytes > c.maxBytes && c.lru.Len() > 0 {
		evicted = append(evicted, c.removeLocked(c.lru.Back()))
	}
	return evicted
}

func (c *lruLocalCache) removeLocked(node *list.Element) string {
	ent := node.Value.(lruEntry)
	c.lru.Remove(node)
	delete(c.items, ent.key)
	delete(c.ttls, ent.key)
	c.bytes -= ent.size
	if c.bytes < 0 {
		c.bytes = 0
	}
	return ent.key
}

func (c *lruLocalCache) notify(keys []string) {
	if c.onEvict == nil {
		return
	}
	for _, key := range keys {
		c.onEvict(key)
	}
}

func approxValueBytes(v interface{}) int64 {
	switch x := v.(type) {
	case memoizeCacheEntry:
		if x.size > 0 {
			return x.size + 32
		}
		return 256
	case []byte:
		return int64(len(x) + 24)
	case string:
		return int64(len(x) + 24)
	default:
		return 256
	}
}
