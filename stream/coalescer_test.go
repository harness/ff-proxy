package stream

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/log"
)

// recorder records everything the fake handler and forwarder are asked to do, in order
type recorder struct {
	mu     sync.Mutex
	events []string
}

func (r *recorder) add(format string, args ...interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, fmt.Sprintf(format, args...))
}

func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func desc(msg domain.SSEMessage) string {
	return fmt.Sprintf("%s/%s/%s/%s@%d", msg.Domain, msg.Event, msg.Environment, msg.Identifier, msg.Version)
}

func descAll(msgs []domain.SSEMessage) string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, desc(m))
	}
	return strings.Join(out, ",")
}

type fakeBatchHandler struct {
	rec *recorder

	// failIDs makes messages with these identifiers fail
	failIDs map[string]bool

	// If set, HandleBatch signals on batchStarted and then waits for batchRelease before returning
	batchStarted chan struct{}
	batchRelease chan struct{}
}

func (f *fakeBatchHandler) HandleMessage(_ context.Context, msg domain.SSEMessage) error {
	f.rec.add("single:%s", desc(msg))
	if f.failIDs[msg.Identifier] {
		return errors.New("failed")
	}
	return nil
}

func (f *fakeBatchHandler) IsBatchable(msg domain.SSEMessage) bool {
	return (msg.Domain == domain.MsgDomainFeature || msg.Domain == domain.MsgDomainSegment) &&
		(msg.Event == domain.EventPatch || msg.Event == domain.EventCreate)
}

func (f *fakeBatchHandler) HandleBatch(_ context.Context, msgs []domain.SSEMessage) []error {
	f.rec.add("batch:%s", descAll(msgs))
	if f.batchStarted != nil {
		f.batchStarted <- struct{}{}
		<-f.batchRelease
	}

	errs := make([]error, len(msgs))
	for i, m := range msgs {
		if f.failIDs[m.Identifier] {
			errs[i] = errors.New("failed")
		}
	}
	return errs
}

type fakeForwarder struct {
	rec *recorder
	err error
}

func (f *fakeForwarder) HandleMessage(_ context.Context, msg domain.SSEMessage) error {
	f.rec.add("forward:%s", desc(msg))
	return f.err
}

func patch(env, id string, version int) domain.SSEMessage {
	return domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventPatch, Environment: env, Identifier: id, Version: version}
}

func del(env, id string) domain.SSEMessage {
	return domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventDelete, Environment: env, Identifier: id}
}

func newTestCoalescer(t *testing.T, h *fakeBatchHandler, fwd *fakeForwarder, opts ...func(*Coalescer)) *Coalescer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return NewCoalescer(ctx, log.NewNoOpLogger(), h, fwd, opts...)
}

func waitForEvents(t *testing.T, rec *recorder, n int) []string {
	t.Helper()
	require.Eventually(t, func() bool { return len(rec.snapshot()) >= n }, 2*time.Second, time.Millisecond, "events: %v", rec.snapshot())
	return rec.snapshot()
}

func TestCoalescer_BatchesAndForwardsAfterRefresh(t *testing.T) {
	rec := &recorder{}
	c := newTestCoalescer(t, &fakeBatchHandler{rec: rec}, &fakeForwarder{rec: rec})

	require.NoError(t, c.HandleMessage(context.Background(), patch("env1", "a", 1)))

	events := waitForEvents(t, rec, 2)
	assert.Equal(t, []string{
		"batch:flag/patch/env1/a@1",
		"forward:flag/patch/env1/a@1",
	}, events, "the message should be forwarded once the cache has been refreshed")
}

func TestCoalescer_LatestEventWinsWhileABatchIsRunning(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, batchStarted: make(chan struct{}), batchRelease: make(chan struct{})}
	c := newTestCoalescer(t, h, &fakeForwarder{rec: rec})
	ctx := context.Background()

	// The first event gets picked up straight away and the batch blocks
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 1)))
	<-h.batchStarted

	// These all arrive while the first batch is running
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 2)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "b", 1)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 3)))
	require.NoError(t, c.HandleMessage(ctx, patch("env2", "a", 1)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "b", 2)))

	h.batchRelease <- struct{}{}
	<-h.batchStarted
	h.batchRelease <- struct{}{}

	events := waitForEvents(t, rec, 2+1+3)
	assert.Equal(t, []string{
		"batch:flag/patch/env1/a@1",
		"forward:flag/patch/env1/a@1",
		// Only the latest event for each flag, in the order each flag was first queued
		"batch:flag/patch/env1/a@3,flag/patch/env1/b@2,flag/patch/env2/a@1",
		"forward:flag/patch/env1/a@3",
		"forward:flag/patch/env1/b@2",
		"forward:flag/patch/env2/a@1",
	}, events)
}

func TestCoalescer_EventsThatFailAreNotForwarded(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, batchStarted: make(chan struct{}), batchRelease: make(chan struct{}), failIDs: map[string]bool{"bad": true}}
	c := newTestCoalescer(t, h, &fakeForwarder{rec: rec})
	ctx := context.Background()

	// Hold the worker so the next two events end up in the same batch
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "first", 1)))
	<-h.batchStarted
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "bad", 1)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "good", 1)))
	h.batchRelease <- struct{}{}
	<-h.batchStarted
	h.batchRelease <- struct{}{}

	events := waitForEvents(t, rec, 2+1+1)
	assert.Equal(t, []string{
		"batch:flag/patch/env1/first@1",
		"forward:flag/patch/env1/first@1",
		"batch:flag/patch/env1/bad@1,flag/patch/env1/good@1",
		"forward:flag/patch/env1/good@1",
	}, events)
}

func TestCoalescer_DeleteDropsQueuedEventsForThatFlag(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, batchStarted: make(chan struct{}), batchRelease: make(chan struct{})}
	c := newTestCoalescer(t, h, &fakeForwarder{rec: rec})
	ctx := context.Background()

	require.NoError(t, c.HandleMessage(ctx, patch("env1", "first", 1)))
	<-h.batchStarted

	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 1)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "b", 1)))

	// The delete has to wait for the running batch, but it drops the queued patch for a straight away
	deleted := make(chan error, 1)
	go func() { deleted <- c.HandleMessage(ctx, del("env1", "a")) }()

	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, stillQueued := c.pending[coalesceKey{domain: domain.MsgDomainFeature, env: "env1", identifier: "a"}]
		return !stillQueued
	}, 2*time.Second, time.Millisecond)

	// Let every remaining batch run to completion. The delete and the batch containing b can happen in either order
	go func() {
		for range h.batchStarted {
			h.batchRelease <- struct{}{}
		}
	}()
	h.batchRelease <- struct{}{}
	require.NoError(t, <-deleted)

	events := waitForEvents(t, rec, 2+1+1+2)
	assert.NotContains(t, events, "batch:flag/patch/env1/a@1,flag/patch/env1/b@1")
	assert.NotContains(t, events, "forward:flag/patch/env1/a@1", "the queued patch for a should have been dropped")
	assert.Contains(t, events, "batch:flag/patch/env1/b@1")
	assert.Contains(t, events, "forward:flag/patch/env1/b@1")
	assert.Contains(t, events, "single:flag/delete/env1/a@0")
	assert.Contains(t, events, "forward:flag/delete/env1/a@0")
	assert.Equal(t, "batch:flag/patch/env1/first@1", events[0])
}

func TestCoalescer_DeleteIsHandledAfterABatchThatIsAlreadyRunning(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, batchStarted: make(chan struct{}), batchRelease: make(chan struct{})}
	c := newTestCoalescer(t, h, &fakeForwarder{rec: rec})
	ctx := context.Background()

	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 1)))
	<-h.batchStarted

	// The patch for a has been taken off the queue and is in flight, so the delete has to wait for it and happen after
	deleted := make(chan error, 1)
	go func() { deleted <- c.HandleMessage(ctx, del("env1", "a")) }()

	select {
	case <-deleted:
		t.Fatal("delete shouldn't be handled while a batch is running")
	case <-time.After(50 * time.Millisecond):
	}

	h.batchRelease <- struct{}{}
	require.NoError(t, <-deleted)

	assert.Equal(t, []string{
		"batch:flag/patch/env1/a@1",
		"forward:flag/patch/env1/a@1",
		"single:flag/delete/env1/a@0",
		"forward:flag/delete/env1/a@0",
	}, rec.snapshot())
}

func TestCoalescer_OtherEventsWaitForQueuedEvents(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, batchStarted: make(chan struct{}), batchRelease: make(chan struct{})}
	c := newTestCoalescer(t, h, &fakeForwarder{rec: rec})
	ctx := context.Background()

	require.NoError(t, c.HandleMessage(ctx, patch("env1", "first", 1)))
	<-h.batchStarted
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 1)))

	envRemoved := domain.SSEMessage{Domain: domain.MsgDomainProxy, Event: domain.EventEnvironmentRemoved, Environments: []string{"env1"}}
	done := make(chan error, 1)
	go func() { done <- c.HandleMessage(ctx, envRemoved) }()

	h.batchRelease <- struct{}{}
	// The queued patch for a is flushed before the environment is removed
	<-h.batchStarted
	h.batchRelease <- struct{}{}

	require.NoError(t, <-done)

	assert.Equal(t, []string{
		"batch:flag/patch/env1/first@1",
		"forward:flag/patch/env1/first@1",
		"batch:flag/patch/env1/a@1",
		"forward:flag/patch/env1/a@1",
		"single:proxy/environmentsRemoved//@0",
		"forward:proxy/environmentsRemoved//@0",
	}, rec.snapshot())
}

func TestCoalescer_SingleEventErrors(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, failIDs: map[string]bool{"a": true}}
	fwd := &fakeForwarder{rec: rec}
	c := newTestCoalescer(t, h, fwd)

	t.Run("an event that fails to be handled isn't forwarded and the error is returned", func(t *testing.T) {
		assert.Error(t, c.HandleMessage(context.Background(), del("env1", "a")))
		assert.Equal(t, []string{"single:flag/delete/env1/a@0"}, rec.snapshot())
	})

	t.Run("a forwarding error is returned", func(t *testing.T) {
		fwd.err = errors.New("forwarding failed")
		assert.ErrorIs(t, c.HandleMessage(context.Background(), del("env1", "b")), fwd.err)
	})
}

func TestCoalescer_Metrics(t *testing.T) {
	rec := &recorder{}
	h := &fakeBatchHandler{rec: rec, batchStarted: make(chan struct{}), batchRelease: make(chan struct{})}
	reg := prometheus.NewRegistry()
	m := NewCoalescerMetrics(reg)
	c := newTestCoalescer(t, h, &fakeForwarder{rec: rec}, WithCoalescerMetrics(m))
	ctx := context.Background()

	require.NoError(t, c.HandleMessage(ctx, patch("env1", "first", 1)))
	<-h.batchStarted

	// Two of these are superseded by a later event for the same flag and one is dropped by the delete
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 1)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 2)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "a", 3)))
	require.NoError(t, c.HandleMessage(ctx, patch("env1", "b", 1)))

	assert.Equal(t, float64(2), testutil.ToFloat64(m.coalesced.WithLabelValues(domain.MsgDomainFeature)))

	h.batchRelease <- struct{}{}
	<-h.batchStarted
	h.batchRelease <- struct{}{}
	waitForEvents(t, rec, 2+1+2)

	count, err := testutil.GatherAndCount(reg, "ff_proxy_sse_refresh_batch_size")
	require.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestCoalescer_ConcurrentEvents(t *testing.T) {
	rec := &recorder{}
	c := newTestCoalescer(t, &fakeBatchHandler{rec: rec}, &fakeForwarder{rec: rec})
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				id := fmt.Sprintf("flag-%d", j%10)
				switch j % 20 {
				case 19:
					_ = c.HandleMessage(ctx, del("env1", id))
				default:
					_ = c.HandleMessage(ctx, patch("env1", id, i*1000+j))
				}
			}
		}(i)
	}
	wg.Wait()

	// Whatever was queued last should be handled eventually, which for every flag is a patch or a delete of that flag
	require.Eventually(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.pending) == 0
	}, 2*time.Second, time.Millisecond)

	// Acquiring processMu proves that no batch is still running
	c.processMu.Lock()
	c.processMu.Unlock() //nolint:staticcheck
}
