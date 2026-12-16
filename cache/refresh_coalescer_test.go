package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/require"
)

type refreshSignaledContext struct {
	context.Context
	once     sync.Once
	signaled chan struct{}
}

func (c *refreshSignaledContext) Done() <-chan struct{} {
	c.once.Do(func() {
		close(c.signaled)
	})
	return c.Context.Done()
}

func refreshMessage(version int) domain.SSEMessage {
	return domain.SSEMessage{
		Domain:      domain.MsgDomainFeature,
		Environment: "env",
		Identifier:  "flag",
		Version:     version,
	}
}

func TestRefreshCoalescerAppliesOnlyFirstAndLatestVersions(t *testing.T) {
	coalescer := newRefreshCoalescer()
	started := make(chan struct{})
	release := make(chan struct{})
	calls := make(chan int, 10)
	leaderErr := make(chan error, 1)
	followerErrs := make(chan error, 4)

	go func() {
		leaderErr <- coalescer.do(context.Background(), refreshMessage(1), func(_ context.Context, msg domain.SSEMessage) error {
			calls <- msg.Version
			if msg.Version == 1 {
				close(started)
				<-release
			}
			return nil
		})
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first refresh")
	}

	for version := 2; version <= 5; version++ {
		go func(version int) {
			followerErrs <- coalescer.do(context.Background(), refreshMessage(version), func(_ context.Context, msg domain.SSEMessage) error {
				calls <- msg.Version
				return nil
			})
		}(version)
		waitForNewestVersion(t, coalescer, version)
	}
	close(release)

	require.NoError(t, <-leaderErr)
	for i := 0; i < 4; i++ {
		require.NoError(t, <-followerErrs)
	}
	close(calls)
	require.Equal(t, []int{1, 5}, drainRefreshCalls(calls))
	require.Empty(t, coalescer.flights)
}

func TestRefreshCoalescerSkipsOlderVersions(t *testing.T) {
	coalescer := newRefreshCoalescer()
	started := make(chan struct{})
	release := make(chan struct{})
	calls := make(chan int, 2)
	leaderErr := make(chan error, 1)
	olderErr := make(chan error, 1)

	refresh := func(_ context.Context, msg domain.SSEMessage) error {
		calls <- msg.Version
		close(started)
		<-release
		return nil
	}
	go func() {
		leaderErr <- coalescer.do(context.Background(), refreshMessage(3), refresh)
	}()
	<-started
	olderCtx := &refreshSignaledContext{Context: context.Background(), signaled: make(chan struct{})}
	go func() {
		olderErr <- coalescer.do(olderCtx, refreshMessage(2), refresh)
	}()
	<-olderCtx.signaled
	close(release)

	require.NoError(t, <-leaderErr)
	require.NoError(t, <-olderErr)
	close(calls)
	require.Equal(t, []int{3}, drainRefreshCalls(calls), "an older event must not replace an active refresh")
}

func TestRefreshCoalescerReturnsLatestErrorToAllCallers(t *testing.T) {
	coalescer := newRefreshCoalescer()
	started := make(chan struct{})
	release := make(chan struct{})
	expected := errors.New("refresh failed")
	leaderErr := make(chan error, 1)
	followerErr := make(chan error, 1)

	refresh := func(_ context.Context, msg domain.SSEMessage) error {
		if msg.Version == 1 {
			close(started)
			<-release
		}
		if msg.Version == 2 {
			return expected
		}
		return nil
	}

	go func() {
		leaderErr <- coalescer.do(context.Background(), refreshMessage(1), refresh)
	}()
	<-started
	go func() {
		followerErr <- coalescer.do(context.Background(), refreshMessage(2), refresh)
	}()

	waitForNewestVersion(t, coalescer, 2)
	close(release)
	require.ErrorIs(t, <-leaderErr, expected)
	require.ErrorIs(t, <-followerErr, expected)
}

func TestRefreshCoalescerRetriesAfterError(t *testing.T) {
	coalescer := newRefreshCoalescer()
	expected := errors.New("refresh failed")
	calls := make(chan int, 2)

	err := coalescer.do(context.Background(), refreshMessage(3), func(_ context.Context, msg domain.SSEMessage) error {
		calls <- msg.Version
		return expected
	})
	require.ErrorIs(t, err, expected)
	require.Empty(t, coalescer.flights)

	err = coalescer.do(context.Background(), refreshMessage(3), func(_ context.Context, msg domain.SSEMessage) error {
		calls <- msg.Version
		return nil
	})
	require.NoError(t, err)
	close(calls)
	require.Equal(t, []int{3, 3}, drainRefreshCalls(calls))
}

func TestRefreshCoalescerDetachesFetchContext(t *testing.T) {
	coalescer := newRefreshCoalescer()
	parent, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	release := make(chan struct{})
	leaderErr := make(chan error, 1)
	followerErr := make(chan error, 1)

	refresh := func(ctx context.Context, msg domain.SSEMessage) error {
		if msg.Version == 1 {
			close(started)
			<-release
			return nil
		}
		return ctx.Err()
	}

	go func() {
		leaderErr <- coalescer.do(parent, refreshMessage(1), refresh)
	}()
	<-started
	cancel()
	go func() {
		followerErr <- coalescer.do(context.Background(), refreshMessage(2), refresh)
	}()

	waitForNewestVersion(t, coalescer, 2)
	close(release)
	require.ErrorIs(t, <-leaderErr, context.Canceled)
	require.NoError(t, <-followerErr)
}

func TestRefreshCoalescerLeaderCancellationDoesNotStopWork(t *testing.T) {
	coalescer := newRefreshCoalescer()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	release := make(chan struct{})
	leaderErr := make(chan error, 1)
	workerErr := make(chan error, 1)

	go func() {
		leaderErr <- coalescer.do(ctx, refreshMessage(1), func(ctx context.Context, _ domain.SSEMessage) error {
			close(started)
			<-release
			workerErr <- ctx.Err()
			return nil
		})
	}()
	<-started
	cancel()

	select {
	case err := <-leaderErr:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("leader remained blocked after cancellation")
	}
	close(release)
	require.NoError(t, <-workerErr, "detached work must not inherit leader cancellation")
	require.Eventually(t, func() bool {
		coalescer.mu.Lock()
		defer coalescer.mu.Unlock()
		return len(coalescer.flights) == 0
	}, time.Second, time.Millisecond)
}

func TestRefreshCoalescerProcessesUpdateAtCompletionBoundary(t *testing.T) {
	coalescer := newRefreshCoalescer()
	key := refreshKey(refreshMessage(0))
	flight := &refreshFlight{
		newest: refreshMessage(1),
		done:   make(chan struct{}),
	}
	coalescer.flights[key] = flight
	calls := make(chan int, 1)
	secondErr := make(chan error, 1)
	secondCtx := &refreshSignaledContext{Context: context.Background(), signaled: make(chan struct{})}

	refresh := func(_ context.Context, msg domain.SSEMessage) error {
		calls <- msg.Version
		return nil
	}
	go func() {
		secondErr <- coalescer.do(secondCtx, refreshMessage(2), refresh)
	}()
	<-secondCtx.signaled

	coalescer.mu.Lock()
	require.True(t, flight.hasPending)
	require.Equal(t, 2, flight.pending.Version)
	coalescer.mu.Unlock()

	// Version 1 is already handled. The worker must process the update that
	// arrived with no pending work instead of finishing immediately.
	coalescer.run(context.Background(), key, flight, refresh)
	require.NoError(t, <-secondErr)
	close(calls)
	require.Equal(t, []int{2}, drainRefreshCalls(calls))
	require.Empty(t, coalescer.flights)
}

func TestRefreshCoalescerOldFinishDoesNotTouchNewerFlight(t *testing.T) {
	coalescer := newRefreshCoalescer()
	key := refreshKey(refreshMessage(1))
	oldFlight := &refreshFlight{done: make(chan struct{})}
	coalescer.flights[key] = oldFlight

	coalescer.mu.Lock()
	coalescer.finishLocked(key, oldFlight, nil)
	coalescer.mu.Unlock()
	require.Empty(t, coalescer.flights)
	select {
	case <-oldFlight.done:
	default:
		t.Fatal("old flight was not completed")
	}

	newFlight := &refreshFlight{done: make(chan struct{})}
	coalescer.flights[key] = newFlight
	coalescer.mu.Lock()
	coalescer.finishLocked(key, oldFlight, nil)
	coalescer.mu.Unlock()

	require.Same(t, newFlight, coalescer.flights[key])
	select {
	case <-newFlight.done:
		t.Fatal("old flight completion closed the new flight")
	default:
	}
}

func TestRefreshCoalescerRemovesFinishedFlights(t *testing.T) {
	coalescer := newRefreshCoalescer()
	for i := 0; i < 100; i++ {
		msg := refreshMessage(i + 1)
		msg.Identifier = fmt.Sprintf("flag-%d", i)
		require.NoError(t, coalescer.do(context.Background(), msg, func(_ context.Context, _ domain.SSEMessage) error {
			return nil
		}))
	}
	require.Empty(t, coalescer.flights)
}

func TestRefreshCoalescerRecoversPanicAndAllowsRetry(t *testing.T) {
	coalescer := newRefreshCoalescer()
	calls := 0

	err := coalescer.do(context.Background(), refreshMessage(1), func(_ context.Context, _ domain.SSEMessage) error {
		calls++
		panic("boom")
	})
	require.EqualError(t, err, "refresh panic: boom")
	require.Empty(t, coalescer.flights)

	err = coalescer.do(context.Background(), refreshMessage(1), func(_ context.Context, _ domain.SSEMessage) error {
		calls++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, calls)
}

func waitForNewestVersion(t *testing.T, coalescer *refreshCoalescer, version int) {
	t.Helper()
	require.Eventually(t, func() bool {
		coalescer.mu.Lock()
		defer coalescer.mu.Unlock()
		flight := coalescer.flights[refreshKey(refreshMessage(0))]
		return flight != nil && flight.newest.Version >= version
	}, time.Second, time.Millisecond)
}

func drainRefreshCalls(calls <-chan int) []int {
	var versions []int
	for version := range calls {
		versions = append(versions, version)
	}
	return versions
}
