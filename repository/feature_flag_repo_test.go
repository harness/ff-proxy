package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harness/ff-proxy/v2/cache"
	clientgen "github.com/harness/ff-proxy/v2/gen/client"

	"github.com/harness/ff-proxy/v2/domain"
)

type failingCache struct {
	cache.Cache
	setKey    string
	deleteKey string
}

func (f failingCache) Set(ctx context.Context, key string, value interface{}) error {
	if key == f.setKey {
		return errors.New("set failed")
	}
	return f.Cache.Set(ctx, key, value)
}

func (f failingCache) Delete(ctx context.Context, key string) error {
	if key == f.deleteKey {
		return errors.New("delete failed")
	}
	return f.Cache.Delete(ctx, key)
}

func newRepositoryTestHashCache(t *testing.T) (cache.Cache, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	return cache.NewHashCache(cache.NewKeyValCache(client), time.Minute, 0), server
}

func TestFeatureFlagRepoTargetedWrites(t *testing.T) {
	ctx := context.Background()
	cacheWithHashes, server := newRepositoryTestHashCache(t)
	repo := NewFeatureFlagRepo(cacheWithHashes)
	flags := make([]domain.FeatureFlag, 20)
	for i := range flags {
		flags[i] = domain.FeatureFlag{Feature: fmt.Sprintf("flag-%d", i), Version: int64Ptr(1)}
	}
	config := domain.FlagConfig{EnvironmentID: "env", FeatureConfigs: flags}
	require.NoError(t, repo.Add(ctx, config))

	updated := flags[3]
	updated.OffVariation = "updated"
	updated.Version = int64Ptr(2)
	flags[3] = updated
	before := server.CommandCount()
	require.NoError(t, repo.ApplyFeaturePatch(ctx, config, updated))
	require.Equal(t, before+3, server.CommandCount(), "one patch must write one collection body, its hash, and one flag")
	got, err := repo.GetByIdentifier(ctx, "env", updated.Feature)
	require.NoError(t, err)
	require.Equal(t, updated.Feature, got.Feature)
	require.Equal(t, updated.OffVariation, got.OffVariation)
	require.Equal(t, updated.Version, got.Version)

	flags = append(flags[:3], flags[4:]...)
	config.FeatureConfigs = flags
	before = server.CommandCount()
	require.NoError(t, repo.ApplyFeatureDelete(ctx, config, updated.Feature))
	require.Equal(t, before+5, server.CommandCount(), "one delete must write one collection body and hash, then read and delete the individual key and its hash")
	_, err = repo.GetByIdentifier(ctx, "env", updated.Feature)
	require.ErrorIs(t, err, domain.ErrCacheNotFound)
}

func TestFeatureFlagRepoTargetedWriteErrors(t *testing.T) {
	ctx := context.Background()
	flag := domain.FeatureFlag{Feature: "one"}
	config := domain.FlagConfig{EnvironmentID: "env", FeatureConfigs: []domain.FeatureFlag{flag}}
	collectionKey := string(domain.NewFeatureConfigsKey("env"))
	individualKey := string(domain.NewFeatureConfigKey("env", "one"))
	for _, tc := range []struct {
		name      string
		setKey    string
		deleteKey string
		apply     func(repo FeatureFlagRepo) error
	}{
		{name: "bulk collection set", setKey: collectionKey, apply: func(repo FeatureFlagRepo) error {
			return repo.Add(ctx, config)
		}},
		{name: "patch collection set", setKey: collectionKey, apply: func(repo FeatureFlagRepo) error {
			return repo.ApplyFeaturePatch(ctx, config, flag)
		}},
		{name: "patch individual set", setKey: individualKey, apply: func(repo FeatureFlagRepo) error {
			return repo.ApplyFeaturePatch(ctx, config, flag)
		}},
		{name: "delete collection set", setKey: collectionKey, apply: func(repo FeatureFlagRepo) error {
			return repo.ApplyFeatureDelete(ctx, config, flag.Feature)
		}},
		{name: "delete individual", deleteKey: individualKey, apply: func(repo FeatureFlagRepo) error {
			return repo.ApplyFeatureDelete(ctx, config, flag.Feature)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend, _ := newRepositoryTestHashCache(t)
			repo := NewFeatureFlagRepo(failingCache{Cache: backend, setKey: tc.setKey, deleteKey: tc.deleteKey})
			require.Error(t, tc.apply(repo))
		})
	}
}

var (
	featureFlagFoo = domain.FeatureFlag{
		DefaultServe: clientgen.Serve{
			Variation: strPtr("true"),
		},
		Environment:   "foo",
		Feature:       "foo",
		Kind:          "boolean",
		OffVariation:  "false",
		Prerequisites: &[]clientgen.Prerequisite{},
		Project:       "foo",
		Rules: &[]clientgen.ServingRule{
			{
				Clauses: []clientgen.Clause{
					{
						Attribute: "name",
						Id:        domain.ToPtr("79f5bca0-17ca-42c2-8934-5cee840fe2e0"),
						Negate:    false,
						Op:        "equal",
						Values: []string{
							"John",
						},
					},
				},
				Priority: 1,
				RuleId:   domain.ToPtr("8756c207-abf8-4202-83fd-dedf5d27e2c2"),
				Serve: clientgen.Serve{
					Variation: strPtr("false"),
				},
			},
		},
		State: clientgen.On,
		VariationToTargetMap: &[]clientgen.VariationMap{
			{
				TargetSegments: &[]string{
					"flagsTeam",
				},
				Targets: &[]clientgen.TargetMap{
					{
						Identifier: "davej",
						Name:       "Dave Johnston",
					},
				},
				Variation: "false",
			},
		},
		Variations: []clientgen.Variation{
			{
				Description: nil,
				Identifier:  "true",
				Name:        strPtr("True"),
				Value:       "true",
			},
			{
				Description: nil,
				Identifier:  "false",
				Name:        strPtr("False"),
				Value:       "false",
			},
		},
		Version: int64Ptr(568),
	}

	featureFlagBar = domain.FeatureFlag{
		DefaultServe: clientgen.Serve{
			Variation: strPtr("true"),
		},
		Environment:   "bar",
		Feature:       "bar",
		Kind:          "boolean",
		OffVariation:  "false",
		Prerequisites: &[]clientgen.Prerequisite{},
		Project:       "bar",
		Rules: &[]clientgen.ServingRule{
			{
				Clauses: []clientgen.Clause{
					{
						Attribute: "name",
						Id:        domain.ToPtr("79f5bca0-17ca-42c2-8934-5cee840fe2e0"),
						Negate:    false,
						Op:        "equal",
						Values: []string{
							"John",
						},
					},
				},
				Priority: 1,
				RuleId:   domain.ToPtr("8756c207-abf8-4202-83fd-dedf5d27e2c2"),
				Serve: clientgen.Serve{
					Variation: strPtr("false"),
				},
			},
		},
		State: clientgen.On,
		VariationToTargetMap: &[]clientgen.VariationMap{
			{
				TargetSegments: &[]string{
					"flagsTeam",
				},
				Targets: &[]clientgen.TargetMap{
					{
						Identifier: "davej",
						Name:       "Dave Johnston",
					},
				},
				Variation: "false",
			},
		},
		Variations: []clientgen.Variation{
			{
				Description: nil,
				Identifier:  "true",
				Name:        strPtr("True"),
				Value:       "true",
			},
			{
				Description: nil,
				Identifier:  "false",
				Name:        strPtr("False"),
				Value:       "false",
			},
		},
		Version: int64Ptr(568),
	}
)

func TestFeatureFlagRepo_GetByIdentifer(t *testing.T) {
	emptyConfig := []domain.FlagConfig{}
	populatedConfig := []domain.FlagConfig{
		{
			EnvironmentID: "123",
			FeatureConfigs: []domain.FeatureFlag{
				featureFlagFoo,
			},
		},
	}

	testCases := map[string]struct {
		cache       cache.Cache
		repoConfig  []domain.FlagConfig
		envID       string
		identifier  string
		shouldErr   bool
		expected    domain.FeatureFlag
		expectedErr error
	}{
		"Given I have an empty cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  emptyConfig,
			envID:       "123",
			identifier:  "foo",
			shouldErr:   true,
			expected:    domain.FeatureFlag{},
			expectedErr: domain.ErrCacheNotFound,
		},
		"Given I have a populated cache and I get an identifier that's in the cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  populatedConfig,
			envID:       "123",
			identifier:  "foo",
			shouldErr:   false,
			expected:    featureFlagFoo,
			expectedErr: nil,
		},
		"Given I have a populated cache and I try to get an identifier that isn't in the cache": {
			cache:       cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig:  emptyConfig,
			envID:       "123",
			identifier:  "bar",
			shouldErr:   true,
			expected:    domain.FeatureFlag{},
			expectedErr: domain.ErrCacheNotFound,
		},
	}

	for desc, tc := range testCases {
		tc := tc
		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()

			repo := NewFeatureFlagRepo(tc.cache)
			assert.Nil(t, repo.Add(ctx, tc.repoConfig...))

			actual, err := repo.GetByIdentifier(context.Background(), tc.envID, tc.identifier)
			if (err != nil) != tc.shouldErr {
				t.Errorf("(%s): error = %v, shouldErr = %v", desc, err, tc.shouldErr)
				ok := errors.Is(err, tc.expectedErr)
				assert.True(t, ok)
			}

			assert.Equal(t, tc.expected, actual)
		})
	}
}

func TestFeatureFlagRepo_Get(t *testing.T) {
	emptyConfig := []domain.FlagConfig{}

	populatedConfig := []domain.FlagConfig{
		{
			EnvironmentID: "123",
			FeatureConfigs: []domain.FeatureFlag{
				featureFlagFoo,
				featureFlagBar,
			},
		},
	}

	testCases := map[string]struct {
		cache      cache.Cache
		repoConfig []domain.FlagConfig
		shouldErr  bool
		expected   []domain.FeatureFlag
	}{
		"Given I call Get with an empty FeatureFlagRepo": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: emptyConfig,
			shouldErr:  true,
			expected:   []domain.FeatureFlag{},
		},
		"Given I call Get with a populated FeatureFlagRepo": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: populatedConfig,
			shouldErr:  false,
			expected:   []domain.FeatureFlag{featureFlagFoo, featureFlagBar},
		},
	}
	for desc, tc := range testCases {
		tc := tc
		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()

			repo := NewFeatureFlagRepo(tc.cache)
			assert.Nil(t, repo.Add(ctx, tc.repoConfig...))

			actual, err := repo.Get(ctx, "123")
			if (err != nil) != tc.shouldErr {
				t.Errorf("(%s): error = %v, shouldErr = %v", desc, err, tc.shouldErr)
			}

			assert.ElementsMatch(t, tc.expected, actual)
		})
	}
}

func TestFeatureFlagRepo_Remove(t *testing.T) {
	emptyConfig := []domain.FlagConfig{}

	populatedConfig := []domain.FlagConfig{
		{
			EnvironmentID: "123",
			FeatureConfigs: []domain.FeatureFlag{
				featureFlagFoo,
				featureFlagBar,
			},
		},
	}

	testCases := map[string]struct {
		cache      cache.Cache
		repoConfig []domain.FlagConfig
		shouldErr  bool
	}{
		"Given I call Remove with and the Feature config does not exist": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: emptyConfig,
			shouldErr:  true,
		},
		"Given I call Remove with and the Feature config does exist": {
			cache:      cache.NewHashCache(cache.NewMemCache(), 1*time.Minute, 1*time.Minute),
			repoConfig: populatedConfig,
			shouldErr:  false,
		},
	}
	for desc, tc := range testCases {
		tc := tc
		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()
			repo := NewFeatureFlagRepo(tc.cache)

			if tc.shouldErr {
				assert.Error(t, repo.RemoveAllFeaturesForEnvironment(ctx, "123"))

			} else {
				assert.Nil(t, repo.Add(ctx, tc.repoConfig...))
				assert.Nil(t, repo.RemoveAllFeaturesForEnvironment(ctx, "123"))
				flags, err := repo.Get(ctx, "123")
				assert.Equal(t, []domain.FeatureFlag{}, flags)
				assert.Error(t, err)

			}
		})
	}
}
