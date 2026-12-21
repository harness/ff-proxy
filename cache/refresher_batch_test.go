package cache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harness/ff-proxy/v2/domain"
	clientgen "github.com/harness/ff-proxy/v2/gen/client"
	"github.com/harness/ff-proxy/v2/log"
)

// batchFixture wires a Refresher to fakes that record how the cache was used.
type batchFixture struct {
	mu sync.Mutex

	// fetchErrs is keyed by identifier and makes fetches for that identifier fail
	fetchErrs map[string]error

	// state of the fake cache
	flags    map[string][]domain.FeatureFlag
	segments map[string][]domain.Segment

	flagFetches    []string
	segmentFetches []string
	flagReads      []string
	segmentReads   []string
	flagWrites     []domain.FlagConfig
	segmentWrites  []domain.SegmentConfig
	inventoryPatch int

	refresher Refresher
}

func newBatchFixture(t *testing.T, retryQueue *RetryQueue) *batchFixture {
	t.Helper()

	f := &batchFixture{
		fetchErrs: map[string]error{},
		flags: map[string][]domain.FeatureFlag{
			"env1": {{Feature: "a", Version: domain.ToPtr(int64(1))}, {Feature: "b", Version: domain.ToPtr(int64(1))}, {Feature: "c", Version: domain.ToPtr(int64(1))}},
			"env2": {{Feature: "x", Version: domain.ToPtr(int64(1))}},
		},
		segments: map[string][]domain.Segment{
			"env1": {{Identifier: "s1", Version: domain.ToPtr(int64(1))}, {Identifier: "s2", Version: domain.ToPtr(int64(1))}},
		},
	}

	client := mockClientService{
		getFeatureConfigByIdentifier: func(_ context.Context, in domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.flagFetches = append(f.flagFetches, in.EnvID+"/"+in.Identifier)
			if err := f.fetchErrs[in.Identifier]; err != nil {
				return clientgen.FeatureConfig{}, err
			}
			return clientgen.FeatureConfig{Feature: in.Identifier, Version: domain.ToPtr(int64(2))}, nil
		},
		getSegmentByIdentifier: func(_ context.Context, in domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.segmentFetches = append(f.segmentFetches, in.EnvID+"/"+in.Identifier)
			if err := f.fetchErrs[in.Identifier]; err != nil {
				return clientgen.Segment{}, err
			}
			return clientgen.Segment{Identifier: in.Identifier, Version: domain.ToPtr(int64(2))}, nil
		},
	}

	flagRepo := mockFlagRepo{
		getFeatureConfigForEnvironmentFn: func(_ context.Context, envID string) ([]domain.FeatureFlag, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.flagReads = append(f.flagReads, envID)
			flags, ok := f.flags[envID]
			return append([]domain.FeatureFlag(nil), flags...), ok
		},
		addFn: func(_ context.Context, values ...domain.FlagConfig) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.flagWrites = append(f.flagWrites, values...)
			return nil
		},
	}

	segmentRepo := mockSegmentRepo{
		getSegmentsForEnvironmentFn: func(_ context.Context, envID string) ([]domain.Segment, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.segmentReads = append(f.segmentReads, envID)
			segs, ok := f.segments[envID]
			return append([]domain.Segment(nil), segs...), ok
		},
		addFn: func(_ context.Context, values ...domain.SegmentConfig) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.segmentWrites = append(f.segmentWrites, values...)
			return nil
		},
	}

	inventoryRepo := mockInventoryRepo{
		patchFn: func(_ context.Context, _ string, patch func(map[string]int64) (map[string]int64, error)) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.inventoryPatch++
			_, err := patch(map[string]int64{})
			return err
		},
	}

	config := mockConfig{
		token:             func() string { return "token" },
		key:               func() string { return "key" },
		clusterIdentifier: func() string { return "1" },
		refreshToken:      func() (string, error) { return "token", nil },
	}

	f.refresher = NewRefresher(log.NewNoOpLogger(), config, client, inventoryRepo, mockAuthRepo{}, flagRepo, segmentRepo, retryQueue)
	return f
}

func flagMsg(env, id string) domain.SSEMessage {
	return domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventPatch, Environment: env, Identifier: id}
}

func segmentMsg(env, id string) domain.SSEMessage {
	return domain.SSEMessage{Domain: domain.MsgDomainSegment, Event: domain.EventPatch, Environment: env, Identifier: id}
}

func TestRefresher_IsBatchable(t *testing.T) {
	r := Refresher{}

	tests := map[string]struct {
		msg      domain.SSEMessage
		expected bool
	}{
		"flag patch":     {msg: domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventPatch}, expected: true},
		"flag create":    {msg: domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventCreate}, expected: true},
		"segment patch":  {msg: domain.SSEMessage{Domain: domain.MsgDomainSegment, Event: domain.EventPatch}, expected: true},
		"segment create": {msg: domain.SSEMessage{Domain: domain.MsgDomainSegment, Event: domain.EventCreate}, expected: true},
		"flag delete":    {msg: domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventDelete}, expected: false},
		"segment delete": {msg: domain.SSEMessage{Domain: domain.MsgDomainSegment, Event: domain.EventDelete}, expected: false},
		"proxy event":    {msg: domain.SSEMessage{Domain: domain.MsgDomainProxy, Event: domain.EventEnvironmentAdded}, expected: false},
		"proxy patch":    {msg: domain.SSEMessage{Domain: domain.MsgDomainProxy, Event: domain.EventPatch}, expected: false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.expected, r.IsBatchable(tc.msg))
		})
	}
}

func TestRefresher_HandleBatch(t *testing.T) {
	t.Run("writes each environment's flags once however many flags changed", func(t *testing.T) {
		f := newBatchFixture(t, nil)

		msgs := []domain.SSEMessage{flagMsg("env1", "a"), flagMsg("env1", "b"), flagMsg("env2", "x"), flagMsg("env1", "c")}
		errs := f.refresher.HandleBatch(context.Background(), msgs)

		require.Len(t, errs, len(msgs))
		for _, err := range errs {
			assert.NoError(t, err)
		}

		assert.ElementsMatch(t, []string{"env1/a", "env1/b", "env1/c", "env2/x"}, f.flagFetches)
		assert.Equal(t, []string{"env1", "env2"}, f.flagReads, "each environment's collection should only be read once")
		assert.Equal(t, 2, f.inventoryPatch)
		require.Len(t, f.flagWrites, 2, "each environment's collection should only be written once")

		assert.Equal(t, "env1", f.flagWrites[0].EnvironmentID)
		require.Len(t, f.flagWrites[0].FeatureConfigs, 3)
		for _, fc := range f.flagWrites[0].FeatureConfigs {
			assert.Equal(t, int64(2), *fc.Version, "flag %s should have been replaced with the fetched version", fc.Feature)
		}

		assert.Equal(t, "env2", f.flagWrites[1].EnvironmentID)
		require.Len(t, f.flagWrites[1].FeatureConfigs, 1)
		assert.Equal(t, int64(2), *f.flagWrites[1].FeatureConfigs[0].Version)
	})

	t.Run("adds flags that aren't cached yet", func(t *testing.T) {
		f := newBatchFixture(t, nil)

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("env1", "new-flag"), flagMsg("env1", "a")})
		assert.Equal(t, []error{nil, nil}, errs)

		require.Len(t, f.flagWrites, 1)
		assert.Len(t, f.flagWrites[0].FeatureConfigs, 4)
	})

	t.Run("handles flags and segments in the same batch", func(t *testing.T) {
		f := newBatchFixture(t, nil)

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("env1", "a"), segmentMsg("env1", "s1"), segmentMsg("env1", "s2"), flagMsg("env1", "b")})
		assert.Equal(t, []error{nil, nil, nil, nil}, errs)

		assert.Len(t, f.flagWrites, 1)
		require.Len(t, f.segmentWrites, 1)
		assert.Equal(t, []string{"env1"}, f.segmentReads)
		assert.Len(t, f.segmentWrites[0].Segments, 2)
		for _, s := range f.segmentWrites[0].Segments {
			assert.Equal(t, int64(2), *s.Version)
		}
	})

	t.Run("only fetches an identifier once if it's in the batch more than once", func(t *testing.T) {
		f := newBatchFixture(t, nil)

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("env1", "a"), flagMsg("env1", "a")})
		assert.Equal(t, []error{nil, nil}, errs)
		assert.Equal(t, []string{"env1/a"}, f.flagFetches)
		assert.Len(t, f.flagWrites, 1)
	})

	t.Run("a failed fetch doesn't stop the others from being applied", func(t *testing.T) {
		f := newBatchFixture(t, nil)
		fetchErr := errors.New("boom")
		f.fetchErrs["b"] = fetchErr

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("env1", "a"), flagMsg("env1", "b"), flagMsg("env1", "c")})
		require.Len(t, errs, 3)

		assert.NoError(t, errs[0])
		assert.ErrorIs(t, errs[1], fetchErr)
		assert.NoError(t, errs[2])

		require.Len(t, f.flagWrites, 1)
		versions := map[string]int64{}
		for _, fc := range f.flagWrites[0].FeatureConfigs {
			versions[fc.Feature] = *fc.Version
		}
		assert.Equal(t, map[string]int64{"a": 2, "b": 1, "c": 2}, versions, "flag b should be left as it was")
	})

	t.Run("nothing is written if every fetch fails", func(t *testing.T) {
		f := newBatchFixture(t, nil)
		f.fetchErrs["a"] = errors.New("boom")

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("env1", "a")})
		require.Len(t, errs, 1)
		assert.Error(t, errs[0])
		assert.Empty(t, f.flagReads)
		assert.Empty(t, f.flagWrites)
		assert.Zero(t, f.inventoryPatch)
	})

	t.Run("every message gets the error if the environment isn't in the cache", func(t *testing.T) {
		f := newBatchFixture(t, nil)

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("unknown", "a"), flagMsg("unknown", "b"), flagMsg("env2", "x")})
		require.Len(t, errs, 3)

		assert.Error(t, errs[0])
		assert.Error(t, errs[1])
		assert.NoError(t, errs[2], "a failure in one environment shouldn't affect another")
		require.Len(t, f.flagWrites, 1)
		assert.Equal(t, "env2", f.flagWrites[0].EnvironmentID)
	})

	t.Run("retryable failures are queued for retry and reported as handled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		queue := NewRetryQueue(log.NewNoOpLogger(), ctx, WithInitialDelay(time.Hour))
		defer queue.Close()

		f := newBatchFixture(t, queue)
		f.fetchErrs["b"] = errors.New("ErrNotFound")
		f.fetchErrs["c"] = errors.New("boom")

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{flagMsg("env1", "a"), flagMsg("env1", "b"), flagMsg("env1", "c"), segmentMsg("env1", "s1")})
		require.Len(t, errs, 4)

		assert.NoError(t, errs[0])
		assert.NoError(t, errs[1], "b failed with a retryable error so it's been queued")
		assert.Error(t, errs[2], "c failed with an error that can't be retried")
		assert.NoError(t, errs[3])

		queue.mu.Lock()
		defer queue.mu.Unlock()
		assert.Contains(t, queue.inQueue, retryKey(domain.MsgDomainFeature, "env1", "b"))
		assert.NotContains(t, queue.inQueue, retryKey(domain.MsgDomainFeature, "env1", "c"))
		assert.NotContains(t, queue.inQueue, retryKey(domain.MsgDomainFeature, "env1", "a"))
	})

	t.Run("messages that can't be batched get an error", func(t *testing.T) {
		f := newBatchFixture(t, nil)

		errs := f.refresher.HandleBatch(context.Background(), []domain.SSEMessage{
			{Domain: domain.MsgDomainFeature, Event: domain.EventDelete, Environment: "env1", Identifier: "a"},
			flagMsg("env1", "b"),
			{Domain: domain.MsgDomainProxy, Event: domain.EventEnvironmentRemoved},
		})
		require.Len(t, errs, 3)

		assert.ErrorIs(t, errs[0], ErrUnexpectedEventType)
		assert.NoError(t, errs[1])
		assert.ErrorIs(t, errs[2], ErrUnexpectedEventType)
		assert.Equal(t, []string{"env1/b"}, f.flagFetches)
	})

	t.Run("an empty batch does nothing", func(t *testing.T) {
		f := newBatchFixture(t, nil)
		assert.Empty(t, f.refresher.HandleBatch(context.Background(), nil))
		assert.Empty(t, f.flagFetches)
	})
}
