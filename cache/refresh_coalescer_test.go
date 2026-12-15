package cache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/require"
)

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

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := coalescer.do(context.Background(), refreshMessage(1), func(_ context.Context, msg domain.SSEMessage) error {
			calls <- msg.Version
			if msg.Version == 1 {
				close(started)
				<-release
			}
			return nil
		})
		require.NoError(t, err)
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first refresh")
	}

	for version := 2; version <= 5; version++ {
		wg.Add(1)
		go func(version int) {
			defer wg.Done()
			err := coalescer.do(context.Background(), refreshMessage(version), func(_ context.Context, msg domain.SSEMessage) error {
				calls <- msg.Version
				return nil
			})
			require.NoError(t, err)
		}(version)

		require.Eventually(t, func() bool {
			coalescer.mu.Lock()
			defer coalescer.mu.Unlock()
			return coalescer.states[refreshKey(refreshMessage(0))].newest.Version >= version
		}, time.Second, time.Millisecond)
	}
	close(release)
	wg.Wait()
	close(calls)

	require.Equal(t, []int{1, 5}, drainRefreshCalls(calls))
}

func TestRefreshCoalescerSkipsOlderVersions(t *testing.T) {
	coalescer := newRefreshCoalescer()
	coalescer.states[refreshKey(refreshMessage(3))] = &refreshCoalescerState{
		newest:      refreshMessage(3),
		initialized: true,
		completed:   true,
	}

	called := false
	err := coalescer.do(context.Background(), refreshMessage(2), func(_ context.Context, msg domain.SSEMessage) error {
		called = true
		return nil
	})
	require.NoError(t, err)
	require.False(t, called, "an older event must not overwrite a newer pending refresh")
}

func TestRefreshCoalescerReturnsLatestErrorToAllCallers(t *testing.T) {
	coalescer := newRefreshCoalescer()
	started := make(chan struct{})
	release := make(chan struct{})
	expected := errors.New("refresh failed")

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

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		require.ErrorIs(t, coalescer.do(context.Background(), refreshMessage(1), refresh), expected)
	}()
	<-started

	wg.Add(1)
	go func() {
		defer wg.Done()
		require.ErrorIs(t, coalescer.do(context.Background(), refreshMessage(2), refresh), expected)
	}()

	require.Eventually(t, func() bool {
		coalescer.mu.Lock()
		defer coalescer.mu.Unlock()
		return coalescer.states[refreshKey(refreshMessage(0))].newest.Version >= 2
	}, time.Second, time.Millisecond)
	close(release)
	wg.Wait()
}

func TestRefreshCoalescerRetriesNewestVersionAfterError(t *testing.T) {
	coalescer := newRefreshCoalescer()
	expected := errors.New("refresh failed")
	calls := make(chan int, 2)

	err := coalescer.do(context.Background(), refreshMessage(3), func(_ context.Context, msg domain.SSEMessage) error {
		calls <- msg.Version
		return expected
	})
	require.ErrorIs(t, err, expected)

	err = coalescer.do(context.Background(), refreshMessage(2), func(_ context.Context, msg domain.SSEMessage) error {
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

	refresh := func(ctx context.Context, msg domain.SSEMessage) error {
		if msg.Version == 1 {
			close(started)
			<-release
			return nil
		}
		return ctx.Err()
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		require.NoError(t, coalescer.do(parent, refreshMessage(1), refresh))
	}()
	<-started
	cancel()

	wg.Add(1)
	go func() {
		defer wg.Done()
		require.NoError(t, coalescer.do(context.Background(), refreshMessage(2), refresh))
	}()

	require.Eventually(t, func() bool {
		coalescer.mu.Lock()
		defer coalescer.mu.Unlock()
		return coalescer.states[refreshKey(refreshMessage(0))].newest.Version == 2
	}, time.Second, time.Millisecond)
	close(release)
	wg.Wait()
}

func TestRefreshCoalescerAcceptsUpdateAsWorkerFinishes(t *testing.T) {
	for i := 0; i < 100; i++ {
		coalescer := newRefreshCoalescer()
		firstReturned := make(chan struct{})
		firstDone := make(chan error, 1)
		calls := make(chan int, 2)

		refresh := func(_ context.Context, msg domain.SSEMessage) error {
			calls <- msg.Version
			if msg.Version == 1 {
				close(firstReturned)
			}
			return nil
		}

		go func() {
			firstDone <- coalescer.do(context.Background(), refreshMessage(1), refresh)
		}()
		<-firstReturned

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := coalescer.do(ctx, refreshMessage(2), refresh)
		cancel()
		require.NoError(t, err)
		require.NoError(t, <-firstDone)
		close(calls)
		require.Equal(t, []int{1, 2}, drainRefreshCalls(calls))
	}
}

func TestRefreshCoalescerRecoversPanicAndAllowsRetry(t *testing.T) {
	coalescer := newRefreshCoalescer()
	calls := 0

	err := coalescer.do(context.Background(), refreshMessage(1), func(_ context.Context, _ domain.SSEMessage) error {
		calls++
		panic("boom")
	})
	require.EqualError(t, err, "refresh panic: boom")

	err = coalescer.do(context.Background(), refreshMessage(1), func(_ context.Context, _ domain.SSEMessage) error {
		calls++
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, calls)
}

func drainRefreshCalls(calls <-chan int) []int {
	var versions []int
	for version := range calls {
		versions = append(versions, version)
	}
	return versions
}
