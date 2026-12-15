package cache

import (
	"context"
	"fmt"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/harness/ff-proxy/v2/domain"
)

// refreshCoalescer coalesces refreshes for one entity and always applies the
// highest event version seen by the time the worker runs.
type refreshCoalescer struct {
	group  *singleflight.Group
	mu     sync.Mutex
	latest map[string]domain.SSEMessage
}

func newRefreshCoalescer() *refreshCoalescer {
	return &refreshCoalescer{
		group:  &singleflight.Group{},
		latest: make(map[string]domain.SSEMessage),
	}
}

func refreshKey(msg domain.SSEMessage) string {
	return fmt.Sprintf("%s|%s|%s", msg.Domain, msg.Environment, msg.Identifier)
}

func (c *refreshCoalescer) do(ctx context.Context, msg domain.SSEMessage, fn func(context.Context, domain.SSEMessage) error) error {
	key := refreshKey(msg)
	c.mu.Lock()
	if latest, ok := c.latest[key]; ok && msg.Version < latest.Version {
		c.mu.Unlock()
		return nil
	}
	c.latest[key] = msg
	c.mu.Unlock()

	_, err, _ := c.group.Do(key, func() (interface{}, error) {
		for {
			c.mu.Lock()
			current := c.latest[key]
			c.mu.Unlock()

			err := fn(ctx, current)

			c.mu.Lock()
			latest := c.latest[key]
			if latest.Version == current.Version {
				delete(c.latest, key)
				c.mu.Unlock()
				return nil, err
			}
			c.mu.Unlock()
		}
	})
	return err
}
