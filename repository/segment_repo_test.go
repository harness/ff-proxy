package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harness/ff-proxy/v2/cache"
	"github.com/harness/ff-proxy/v2/domain"
	clientgen "github.com/harness/ff-proxy/v2/gen/client"
)

func TestSegmentRepoTargetedWrites(t *testing.T) {
	ctx := context.Background()
	cacheWithHashes, server := newRepositoryTestHashCache(t)
	repo := NewSegmentRepo(cacheWithHashes)
	segments := make([]domain.Segment, 20)
	for i := range segments {
		segments[i] = domain.Segment{Identifier: fmt.Sprintf("segment-%d", i), Version: int64Ptr(1)}
	}
	config := domain.SegmentConfig{EnvironmentID: "env", Segments: segments}
	require.NoError(t, repo.Add(ctx, config))

	updated := segments[3]
	updated.Name = "updated"
	updated.Version = int64Ptr(2)
	updated.ServingRules = &[]clientgen.GroupServingRule{{Clauses: []clientgen.Clause{{Attribute: "name", Op: "equal", Values: []string{"one"}}}}}
	segments[3] = updated
	before := server.CommandCount()
	require.NoError(t, repo.ApplySegmentPatch(ctx, config, updated))
	require.Equal(t, before+3, server.CommandCount(), "one patch must write one collection body, its hash, and one segment")
	got, err := repo.GetByIdentifier(ctx, "env", updated.Identifier)
	require.NoError(t, err)
	require.Equal(t, "updated", got.Name)
	require.NotNil(t, got.Rules)
	require.Len(t, *got.Rules, 1, "targeted writes must preserve serving-rule conversion")

	segments = append(segments[:3], segments[4:]...)
	config.Segments = segments
	before = server.CommandCount()
	require.NoError(t, repo.ApplySegmentDelete(ctx, config, updated.Identifier))
	require.Equal(t, before+5, server.CommandCount(), "one delete must write one collection body and hash, then read and delete the individual key and its hash")
	_, err = repo.GetByIdentifier(ctx, "env", updated.Identifier)
	require.ErrorIs(t, err, domain.ErrCacheNotFound)
}

func TestSegmentRepoTargetedWriteErrors(t *testing.T) {
	ctx := context.Background()
	segment := domain.Segment{Identifier: "one"}
	config := domain.SegmentConfig{EnvironmentID: "env", Segments: []domain.Segment{segment}}
	collectionKey := string(domain.NewSegmentsKey("env"))
	individualKey := string(domain.NewSegmentKey("env", "one"))
	for _, tc := range []struct {
		name      string
		setKey    string
		deleteKey string
		apply     func(repo SegmentRepo) error
	}{
		{name: "bulk collection set", setKey: collectionKey, apply: func(repo SegmentRepo) error {
			return repo.Add(ctx, config)
		}},
		{name: "patch collection set", setKey: collectionKey, apply: func(repo SegmentRepo) error {
			return repo.ApplySegmentPatch(ctx, config, segment)
		}},
		{name: "patch individual set", setKey: individualKey, apply: func(repo SegmentRepo) error {
			return repo.ApplySegmentPatch(ctx, config, segment)
		}},
		{name: "delete collection set", setKey: collectionKey, apply: func(repo SegmentRepo) error {
			return repo.ApplySegmentDelete(ctx, config, segment.Identifier)
		}},
		{name: "delete individual", deleteKey: individualKey, apply: func(repo SegmentRepo) error {
			return repo.ApplySegmentDelete(ctx, config, segment.Identifier)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, _ := newRepositoryTestHashCache(t)
			repo := NewSegmentRepo(failingCache{Cache: backend, setKey: tc.setKey, deleteKey: tc.deleteKey})
			require.Error(t, tc.apply(repo))
		})
	}
}

var (
	segmentFoo = domain.Segment{
		CreatedAt:   int64Ptr(123),
		Environment: strPtr("featureFlagsQA"),
		Identifier:  "foo",
		ModifiedAt:  int64Ptr(456),
		Name:        "fooSegment",
		Excluded:    &[]clientgen.Target{},
		Included:    &[]clientgen.Target{},
		Rules:       &[]clientgen.Clause{},
		Tags:        &[]clientgen.Tag{},
		Version:     int64Ptr(12),
	}

	segmentBar = domain.Segment{
		CreatedAt:   int64Ptr(123),
		Environment: strPtr("featureFlagsQA"),
		Identifier:  "bar",
		ModifiedAt:  int64Ptr(456),
		Name:        "barSegment",
		Excluded:    &[]clientgen.Target{},
		Included:    &[]clientgen.Target{},
		Rules:       &[]clientgen.Clause{},
		Tags:        &[]clientgen.Tag{},
		Version:     int64Ptr(12),
	}
)

func TestSegmentRepo_GetByIdentifer(t *testing.T) {
	emptyConfig := []domain.SegmentConfig{}
	populatedConfig := []domain.SegmentConfig{
		{
			EnvironmentID: "123",
			Segments:      []domain.Segment{segmentFoo, segmentBar},
		},
	}
	testCases := map[string]struct {
		cache       cache.Cache
		repoConfig  []domain.SegmentConfig
		envID       string
		identifier  string
		shouldErr   bool
		expected    domain.Segment
		expectedErr error
	}{
		"Given I have an empty cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  emptyConfig,
			envID:       "123",
			identifier:  "foo",
			shouldErr:   true,
			expected:    domain.Segment{},
			expectedErr: domain.ErrCacheNotFound,
		},
		"Given I have a populated cache and I get identifier=foo that's in the cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  populatedConfig,
			envID:       "123",
			identifier:  "foo",
			shouldErr:   false,
			expected:    segmentFoo,
			expectedErr: nil,
		},
		"Given I have a populated cache and I get an identifier=bar that's in the cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  populatedConfig,
			envID:       "123",
			identifier:  "bar",
			shouldErr:   false,
			expected:    segmentBar,
			expectedErr: nil,
		},
		"Given I have a populated cache and I try to get an identifier that isn't in the cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  emptyConfig,
			envID:       "123",
			identifier:  "bar",
			shouldErr:   true,
			expected:    domain.Segment{},
			expectedErr: domain.ErrCacheNotFound,
		},
	}

	for desc, tc := range testCases {
		tc := tc
		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()

			repo := NewSegmentRepo(tc.cache)
			assert.Nil(t, repo.Add(ctx, tc.repoConfig...))

			actual, err := repo.GetByIdentifier(ctx, tc.envID, tc.identifier)
			if (err != nil) != tc.shouldErr {
				t.Errorf("(%s): error = %v, shouldErr = %v", desc, err, tc.shouldErr)
				ok := errors.Is(err, tc.expectedErr)
				assert.True(t, ok)
			}

			assert.Equal(t, tc.expected, actual)
		})
	}
}

func TestSegmentRepoGet(t *testing.T) {

	emptyConfig := []domain.SegmentConfig{}
	populatedConfig := []domain.SegmentConfig{
		{
			EnvironmentID: "123",
			Segments:      []domain.Segment{segmentFoo, segmentBar},
		},
	}
	testCases := map[string]struct {
		cache      cache.Cache
		repoConfig []domain.SegmentConfig
		shouldErr  bool
		expected   []domain.Segment
	}{
		"Given I call Get with an empty SegmentRepo": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: emptyConfig,
			shouldErr:  true,
			expected:   []domain.Segment{},
		},
		"Given I call Get with a populated SegmentRepo": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: populatedConfig,
			shouldErr:  false,
			expected:   []domain.Segment{segmentFoo, segmentBar},
		},
	}
	for desc, tc := range testCases {
		tc := tc
		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()

			repo := NewSegmentRepo(tc.cache)
			assert.Nil(t, repo.Add(ctx, tc.repoConfig...))

			actual, err := repo.Get(ctx, "123")
			if (err != nil) != tc.shouldErr {
				t.Errorf("(%s): error = %v, shouldErr = %v", desc, err, tc.shouldErr)
			}

			assert.ElementsMatch(t, tc.expected, actual)
		})
	}
}

func TestSegmentRepo_Remove(t *testing.T) {
	emptyConfig := []domain.SegmentConfig{}
	populatedConfig := []domain.SegmentConfig{
		{
			EnvironmentID: "123",
			Segments:      []domain.Segment{segmentFoo, segmentBar},
		},
	}
	testCases := map[string]struct {
		cache      cache.Cache
		repoConfig []domain.SegmentConfig
		shouldErr  bool
	}{
		"Given I call Remove with and the Segment config does not exist": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: emptyConfig,
			shouldErr:  true,
		},
		"Given I call Remove with and the Segment config does exist": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: populatedConfig,
			shouldErr:  false,
		},
	}
	for desc, tc := range testCases {
		tc := tc
		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()
			repo := NewSegmentRepo(tc.cache)

			if tc.shouldErr {
				assert.Error(t, repo.RemoveAllSegmentsForEnvironment(ctx, "123"))

			} else {
				assert.Nil(t, repo.Add(ctx, tc.repoConfig...))
				assert.Nil(t, repo.RemoveAllSegmentsForEnvironment(ctx, "123"))
				flags, err := repo.Get(ctx, "123")
				assert.Equal(t, []domain.Segment{}, flags)
				assert.Error(t, err)

			}
		})
	}
}
