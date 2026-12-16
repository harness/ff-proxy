package cache

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/harness/ff-proxy/v2/domain"
)

const refreshCoalescerTimeout = time.Minute

type refreshFlight struct {
	newest     domain.SSEMessage
	pending    domain.SSEMessage
	done       chan struct{}
	err        error
	waiters    int
	hasPending bool
	finishOnce sync.Once
}

// refreshCoalescer coalesces refreshes for one entity and always applies the
// highest event version seen by the time the worker runs. Finished flights are
// removed so the map contains only active work.
type refreshCoalescer struct {
	mu           sync.Mutex
	flights      map[string]*refreshFlight
	beforeFinish func() // test-only completion-boundary hook
}

func newRefreshCoalescer() *refreshCoalescer {
	return &refreshCoalescer{flights: make(map[string]*refreshFlight)}
}

func refreshKey(msg domain.SSEMessage) string {
	return fmt.Sprintf("%s|%s|%s", msg.Domain, msg.Environment, msg.Identifier)
}

func (c *refreshCoalescer) do(ctx context.Context, msg domain.SSEMessage, fn func(context.Context, domain.SSEMessage) error) error {
	key := refreshKey(msg)

	c.mu.Lock()
	if flight := c.flights[key]; flight != nil {
		flight.waiters++
		if msg.Version > flight.newest.Version {
			flight.newest = msg
			flight.pending = msg
			flight.hasPending = true
		}
		c.mu.Unlock()
		return c.wait(ctx, flight)
	}

	flight := &refreshFlight{
		newest:     msg,
		pending:    msg,
		done:       make(chan struct{}),
		waiters:    1,
		hasPending: true,
	}
	c.flights[key] = flight
	c.mu.Unlock()

	go c.run(ctx, key, flight, fn)
	return c.wait(ctx, flight)
}

func (c *refreshCoalescer) run(parent context.Context, key string, flight *refreshFlight, fn func(context.Context, domain.SSEMessage) error) {
	defer func() {
		recovered := recover()
		c.mu.Lock()
		c.finishLocked(key, flight, recovered)
		c.mu.Unlock()
	}()

	for {
		c.mu.Lock()
		if !flight.hasPending && c.beforeFinish != nil {
			beforeFinish := c.beforeFinish
			c.mu.Unlock()
			beforeFinish()
			c.mu.Lock()
		}
		if !flight.hasPending {
			c.finishLocked(key, flight, nil)
			c.mu.Unlock()
			return
		}
		current := flight.pending
		flight.hasPending = false
		c.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), refreshCoalescerTimeout)
		err := callRefresh(ctx, current, fn)
		cancel()

		c.mu.Lock()
		flight.err = err
		c.mu.Unlock()
	}
}

func callRefresh(ctx context.Context, msg domain.SSEMessage, fn func(context.Context, domain.SSEMessage) error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("refresh panic: %v", recovered)
		}
	}()
	return fn(ctx, msg)
}

// finishLocked completes a flight once and removes only that flight from the
// active map. c.mu must be held.
func (c *refreshCoalescer) finishLocked(key string, flight *refreshFlight, recovered interface{}) {
	flight.finishOnce.Do(func() {
		if recovered != nil {
			flight.err = fmt.Errorf("refresh panic: %v", recovered)
		}
		if c.flights[key] == flight {
			delete(c.flights, key)
		}
		close(flight.done)
	})
}

func (c *refreshCoalescer) wait(ctx context.Context, flight *refreshFlight) error {
	defer func() {
		c.mu.Lock()
		flight.waiters--
		c.mu.Unlock()
	}()

	select {
	case <-flight.done:
		return c.result(flight)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *refreshCoalescer) result(flight *refreshFlight) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return flight.err
}
