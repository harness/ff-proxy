package cache

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/harness/ff-proxy/v2/domain"
)

const refreshCoalescerTimeout = time.Minute

type refreshCoalescerState struct {
	newest      domain.SSEMessage
	pending     domain.SSEMessage
	done        chan struct{}
	err         error
	initialized bool
	hasPending  bool
	running     bool
	completed   bool
}

// refreshCoalescer coalesces refreshes for one entity and always applies the
// highest event version seen by the time the worker runs.
type refreshCoalescer struct {
	mu     sync.Mutex
	states map[string]*refreshCoalescerState
}

func newRefreshCoalescer() *refreshCoalescer {
	return &refreshCoalescer{states: make(map[string]*refreshCoalescerState)}
}

func refreshKey(msg domain.SSEMessage) string {
	return fmt.Sprintf("%s|%s|%s", msg.Domain, msg.Environment, msg.Identifier)
}

func (c *refreshCoalescer) do(ctx context.Context, msg domain.SSEMessage, fn func(context.Context, domain.SSEMessage) error) error {
	key := refreshKey(msg)

	c.mu.Lock()
	state := c.states[key]
	if state == nil {
		state = &refreshCoalescerState{}
		c.states[key] = state
	}

	newer := !state.initialized || msg.Version > state.newest.Version
	if newer {
		state.newest = msg
		state.initialized = true
	}

	if state.running {
		if newer {
			state.pending = msg
			state.hasPending = true
		}
		done := state.done
		c.mu.Unlock()
		return c.wait(ctx, state, done)
	}

	if !newer && state.completed && state.err == nil {
		c.mu.Unlock()
		return nil
	}

	// A retry for an older event refreshes the newest known version instead.
	state.pending = state.newest
	state.hasPending = true
	state.running = true
	state.completed = false
	state.done = make(chan struct{})
	done := state.done
	c.mu.Unlock()

	c.run(ctx, state, fn)
	return c.result(state, done)
}

func (c *refreshCoalescer) run(parent context.Context, state *refreshCoalescerState, fn func(context.Context, domain.SSEMessage) error) {
	finished := false
	defer func() {
		if finished {
			return
		}
		recovered := recover()
		c.mu.Lock()
		defer c.mu.Unlock()
		if !state.running {
			return
		}
		if recovered != nil {
			state.err = fmt.Errorf("refresh panic: %v", recovered)
		}
		c.finishLocked(state)
	}()

	for {
		c.mu.Lock()
		if !state.hasPending {
			c.finishLocked(state)
			finished = true
			c.mu.Unlock()
			return
		}
		current := state.pending
		state.hasPending = false
		c.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), refreshCoalescerTimeout)
		err := callRefresh(ctx, current, fn)
		cancel()

		c.mu.Lock()
		state.err = err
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

// finishLocked completes the current run. c.mu must be held.
func (c *refreshCoalescer) finishLocked(state *refreshCoalescerState) {
	state.running = false
	state.completed = true
	close(state.done)
}

func (c *refreshCoalescer) wait(ctx context.Context, state *refreshCoalescerState, done chan struct{}) error {
	select {
	case <-done:
		return c.result(state, done)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *refreshCoalescer) result(state *refreshCoalescerState, done chan struct{}) error {
	<-done
	c.mu.Lock()
	defer c.mu.Unlock()
	return state.err
}
