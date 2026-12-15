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

type refreshDoneContext struct {
	context.Context
	once     sync.Once
	signaled chan struct{}
}

func (c *refreshDoneContext) Done() <-chan struct{} {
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
			return coalescer.latest[refreshKey(refreshMessage(0))].Version >= version
		}, time.Second, time.Millisecond)
	}
	close(release)
	wg.Wait()
	close(calls)

	require.Equal(t, []int{1, 5}, drainRefreshCalls(calls))
}

func TestRefreshCoalescerSkipsOlderVersions(t *testing.T) {
	coalescer := newRefreshCoalescer()
	coalescer.latest[refreshKey(refreshMessage(3))] = refreshMessage(3)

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
		return coalescer.latest[refreshKey(refreshMessage(0))].Version >= 2
	}, time.Second, time.Millisecond)
	close(release)
	wg.Wait()
}

func drainRefreshCalls(calls <-chan int) []int {
	var versions []int
	for version := range calls {
		versions = append(versions, version)
	}
	return versions
}
