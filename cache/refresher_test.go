package cache

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harness/ff-proxy/v2/domain"
	clientgen "github.com/harness/ff-proxy/v2/gen/client"
	"github.com/harness/ff-proxy/v2/log"
)

func TestRefresher_HandleMessage(t *testing.T) {
	type args struct {
		message domain.SSEMessage
	}

	type mocks struct {
		clientService mockClientService
	}

	type expected struct {
		err error
	}

	testCases := map[string]struct {
		args      args
		mocks     mocks
		expected  expected
		shouldErr bool
	}{
		"Given I have an SSEMessage with the domain 'Foo'": {
			args: args{
				message: domain.SSEMessage{Domain: "Foo"},
			},
			mocks: mocks{
				clientService: mockClientService{},
			},
			expected:  expected{err: ErrUnexpectedMessageDomain},
			shouldErr: true,
		},
		"Given I have an SSEMessage with the domain 'flag' event 'foo'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainFeature,
					Event:  "foo",
				},
			},
			mocks: mocks{
				clientService: mockClientService{},
			},
			expected:  expected{err: ErrUnexpectedEventType},
			shouldErr: true,
		},
		"Given I have an SSEMessage with the domain 'target-segment' event 'foo'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainSegment,
					Event:  "foo",
				},
			},
			mocks: mocks{
				clientService: mockClientService{},
			},
			expected:  expected{err: ErrUnexpectedEventType},
			shouldErr: true,
		},
		"Given I have an SSEMessage with the domain 'flag' event 'patch'": {
			args: args{
				message: domain.SSEMessage{
					Domain:      domain.MsgDomainFeature,
					Event:       domain.EventPatch,
					Environment: "123",
				},
			},
			mocks: mocks{clientService: mockClientService{getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
				return clientgen.FeatureConfig{Feature: "Foobar", Version: domain.ToPtr(int64(2))}, nil
			}}},
			expected: expected{
				err: nil,
			},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'flag' event 'create'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainFeature,
					Event:  domain.EventCreate,
				},
			},
			mocks: mocks{clientService: mockClientService{getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
				return clientgen.FeatureConfig{Feature: "Foobar", Version: domain.ToPtr(int64(2))}, nil
			}}},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'flag' event 'delete'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainFeature,
					Event:  domain.EventDelete,
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'target-segment' event 'patch'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainSegment,
					Event:  domain.EventPatch,
				},
			},
			mocks: mocks{clientService: mockClientService{getSegmentByIdentifier: func(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
				return clientgen.Segment{
					Identifier: "bar",
				}, nil
			}}},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'target-segment' event 'create'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainSegment,
					Event:  domain.EventCreate,
				},
			},
			mocks: mocks{clientService: mockClientService{getSegmentByIdentifier: func(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
				return clientgen.Segment{
					Identifier: "foo",
				}, nil
			}}},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'target-segment' event 'delete'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainSegment,
					Event:  domain.EventDelete,
				},
			},
			mocks: mocks{
				clientService: mockClientService{},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'proxyPatch' event 'foo'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainProxy,
					Event:  "foo",
				},
			},
			expected:  expected{err: ErrUnexpectedEventType},
			shouldErr: true,
		},
		"Given I have an SSEMessage with the event 'proxy' event 'proxyKeyDeleted'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainProxy,
					Event:  domain.EventProxyKeyDeleted,
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'proxy' event 'environmentsAdded'": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentAdded,
					Environments: []string{"123"},
				},
			},
			mocks: mocks{clientService: mockClientService{PageProxyConfigFn: func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
				return []domain.ProxyConfig{}, nil
			}}},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'proxy' event 'environmentsRemoved'": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentRemoved,
					Environments: []string{"123"},
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'proxy' event 'apiKeyAdded'": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventAPIKeyAdded,
					Environments: []string{"test_env"},
					APIKey:       "test_apikey",
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'proxy' event 'apiKeyRemoved'": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventAPIKeyRemoved,
					Environments: []string{"test_env"},
					APIKey:       "test_apikey",
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		"Given I have an SSEMessage with the domain 'proxy' event 'deleteProxyKey'": {
			args: args{
				message: domain.SSEMessage{
					Domain: domain.MsgDomainProxy,
					Event:  domain.EventProxyKeyDeleted,
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
	}

	authRepo := mockAuthRepo{
		addFn: func(ctx context.Context, values ...domain.AuthConfig) error {
			return nil
		},
		removeFn: func(ctx context.Context, id []string) error {
			return nil
		},
		patchAPIConfigForEnvironmentFn: func(ctx context.Context, envID, apikey, action string) error {
			return nil
		},
		removeAllKeysForEnvironmentFn: func(ctx context.Context, envID string) error {
			return nil
		},
		getKeysForEnvironmentFn: func(ctx context.Context, envID string) ([]string, error) {
			return []string{}, nil
		},
	}
	flagRepo := mockFlagRepo{
		removeAllFeaturesForEnvironmentFn: func(ctx context.Context, id string) error {
			return nil
		},
		removeFn: func(ctx context.Context, id string) error {
			return nil
		},
		addFn: func(ctx context.Context, values ...domain.FlagConfig) error {
			return nil
		},
		getFeatureConfigForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.FeatureFlag, bool) {
			return []domain.FeatureFlag{}, true
		},
	}
	segmentRepo := mockSegmentRepo{

		addFn: func(ctx context.Context, values ...domain.SegmentConfig) error {
			return nil
		},
		removeFn: func(ctx context.Context, id string) error {
			return nil
		},
		removeAllSegmentsForEnvironmentFn: func(ctx context.Context, id string) error {
			return nil
		},
		getSegmentsForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.Segment, bool) {
			return []domain.Segment{}, true
		},
	}
	config := mockConfig{
		populate: func(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error {
			return nil
		},
		setProxyConfigFn: func(proxyConfig []domain.ProxyConfig) {},
	}
	inventoryRepo := mockInventoryRepo{
		addFn: func(ctx context.Context, key string, assets map[string]int64) error {
			return nil
		},
		removeFn: func(ctx context.Context, key string) error {
			return nil
		},
		getFn: func(ctx context.Context, key string) (map[string]int64, error) {
			return map[string]int64{}, nil
		},
		patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
			return nil
		},
		buildAssetListFromConfigFn: func(config []domain.ProxyConfig) (map[string]int64, error) {
			return map[string]int64{}, nil
		},
		cleanupFn: func(ctx context.Context, key string, config []domain.ProxyConfig) ([]domain.SSEMessage, error) {
			return []domain.SSEMessage{}, nil
		},
		getKeysForEnvironmentFn: func(ctx context.Context, env string) (map[string]string, error) {
			return map[string]string{}, nil
		},
	}
	for desc, tc := range testCases {
		desc := desc
		tc := tc

		t.Run(desc, func(t *testing.T) {

			r := NewRefresher(log.NewNoOpLogger(), config, tc.mocks.clientService, inventoryRepo, authRepo, flagRepo, segmentRepo, nil)
			err := r.HandleMessage(context.Background(), tc.args.message)
			if tc.shouldErr {
				assert.NotNil(t, err)
				assert.True(t, errors.Is(err, tc.expected.err))
			} else {
				assert.Nil(t, err)
			}
		})
	}
}

func TestRefresher_handleAddEnvironmentEvent(t *testing.T) {
	internalErr := errors.New("internal error")
	type args struct {
		message       domain.SSEMessage
		clientService mockClientService
	}

	type expected struct {
		err error
	}

	testCases := map[string]struct {
		args      args
		expected  expected
		shouldErr bool
	}{
		"Given I have error while attempting to fetch proxyConfig": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentAdded,
					Environments: []string{uuid.NewString(), uuid.NewString()},
				},
				clientService: mockClientService{
					PageProxyConfigFn: func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
						return []domain.ProxyConfig{}, internalErr
					},
				},
			},
			expected:  expected{err: internalErr},
			shouldErr: true,
		},
		"Given I have an environment list not empty fetch proxyConfig": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentAdded,
					Environments: []string{uuid.NewString(), uuid.NewString()},
				},
				clientService: mockClientService{
					PageProxyConfigFn: func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
						return []domain.ProxyConfig{}, nil
					},
				},
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
	}

	authRepo := mockAuthRepo{
		addFn: func(ctx context.Context, values ...domain.AuthConfig) error {
			return nil
		},
		patchAPIConfigForEnvironmentFn: func(ctx context.Context, envID, apikey, action string) error {
			return nil
		},
	}
	flagRepo := mockFlagRepo{}
	segmentRepo := mockSegmentRepo{}
	config := mockConfig{
		populate: func(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error {
			return nil
		},
		setProxyConfigFn: func(proxyConfig []domain.ProxyConfig) {

		},
	}

	inventoryRepo := mockInventoryRepo{
		patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
			return nil
		},

		buildAssetListFromConfigFn: func(config []domain.ProxyConfig) (map[string]int64, error) {
			return map[string]int64{}, nil
		},
	}
	for desc, tc := range testCases {
		desc := desc
		tc := tc

		t.Run(desc, func(t *testing.T) {
			r := NewRefresher(log.NewNoOpLogger(), config, tc.args.clientService, inventoryRepo, authRepo, flagRepo, segmentRepo, nil)
			err := r.HandleMessage(context.Background(), tc.args.message)
			if tc.shouldErr {
				assert.NotNil(t, err)
				assert.True(t, errors.Is(err, tc.expected.err))
			} else {
				assert.Nil(t, err)
			}
		})
	}
}

func TestRefresher_handleRemoveEnvironmentEvent(t *testing.T) {
	internalErr := errors.New("internal error")
	type args struct {
		message       domain.SSEMessage
		clientService mockClientService
	}

	type expected struct {
		err error
	}

	type mocks struct {
		authRepo      mockAuthRepo
		flagRepo      mockFlagRepo
		segmentRepo   mockSegmentRepo
		inventoryRepo mockInventoryRepo
	}

	authRepo := mockAuthRepo{
		addFn: func(ctx context.Context, values ...domain.AuthConfig) error {
			return nil
		},
		patchAPIConfigForEnvironmentFn: func(ctx context.Context, envID, apikey, action string) error {
			return nil
		},
		removeAllKeysForEnvironmentFn: func(ctx context.Context, envID string) error {
			return nil
		},
	}
	flagRepo := mockFlagRepo{}
	segmentRepo := mockSegmentRepo{}
	config := mockConfig{
		populate: func(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error {
			return nil
		},
		setProxyConfigFn: func(proxyConfig []domain.ProxyConfig) {

		},
		key: func() string {
			return "key"
		},
	}
	inventoryRepo := mockInventoryRepo{
		patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
			return nil
		},
		buildAssetListFromConfigFn: func(config []domain.ProxyConfig) (map[string]int64, error) {
			return map[string]int64{}, nil
		},
	}

	testCases := map[string]struct {
		args      args
		mocks     mocks
		expected  expected
		shouldErr bool
	}{
		"Given I have error while attempting to fetch proxyConfig": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentAdded,
					Environments: []string{uuid.NewString(), uuid.NewString()},
				},
				clientService: mockClientService{
					PageProxyConfigFn: func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
						return []domain.ProxyConfig{}, internalErr
					},
				},
			},
			mocks: mocks{
				authRepo:      authRepo,
				flagRepo:      flagRepo,
				segmentRepo:   segmentRepo,
				inventoryRepo: inventoryRepo,
			},
			expected:  expected{err: internalErr},
			shouldErr: true,
		},
		"Given I have an environment list not empty fetch proxyConfig": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentAdded,
					Environments: []string{uuid.NewString(), uuid.NewString()},
				},
				clientService: mockClientService{
					PageProxyConfigFn: func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
						return []domain.ProxyConfig{}, nil
					},
				},
			},
			mocks: mocks{
				authRepo:      authRepo,
				flagRepo:      flagRepo,
				segmentRepo:   segmentRepo,
				inventoryRepo: inventoryRepo,
			},
			expected:  expected{err: nil},
			shouldErr: false,
		},
		// This tests that we'll call all repo.Remove funcs and not just error out on the first one
		// that returns a domain.ErrCacheNotFound
		"Given I call handleRemoveEnvironmentEvent and all the repos return domain.ErrCacheNotFound": {
			args: args{
				message: domain.SSEMessage{
					Domain:       domain.MsgDomainProxy,
					Event:        domain.EventEnvironmentRemoved,
					Environments: []string{uuid.NewString(), uuid.NewString()},
				},
				clientService: mockClientService{
					PageProxyConfigFn: func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
						return []domain.ProxyConfig{}, nil
					},
				},
			},
			mocks: mocks{
				authRepo: mockAuthRepo{
					getKeysForEnvironmentFn: func(ctx context.Context, envID string) ([]string, error) {
						return []string{}, domain.ErrCacheNotFound
					},
					removeAllKeysForEnvironmentFn: func(ctx context.Context, envID string) error {
						return domain.ErrCacheNotFound
					},
				},
				flagRepo: mockFlagRepo{
					removeAllFeaturesForEnvironmentFn: func(ctx context.Context, id string) error {
						return domain.ErrCacheNotFound
					},
				},
				segmentRepo: mockSegmentRepo{
					removeAllSegmentsForEnvironmentFn: func(ctx context.Context, envID string) error {
						return domain.ErrCacheNotFound
					},
				},
				inventoryRepo: mockInventoryRepo{
					patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
						return domain.ErrCacheInternal
					},
					getKeysForEnvironmentFn: func(ctx context.Context, env string) (map[string]string, error) {
						return map[string]string{}, domain.ErrCacheNotFound
					},
				},
			},
			expected:  expected{err: domain.ErrCacheInternal},
			shouldErr: true,
		},
	}

	for desc, tc := range testCases {
		desc := desc
		tc := tc

		t.Run(desc, func(t *testing.T) {
			r := NewRefresher(log.NewNoOpLogger(), config, tc.args.clientService, tc.mocks.inventoryRepo, tc.mocks.authRepo, tc.mocks.flagRepo, tc.mocks.segmentRepo, nil)
			err := r.HandleMessage(context.Background(), tc.args.message)
			if tc.shouldErr {
				assert.NotNil(t, err)
				assert.True(t, errors.Is(err, tc.expected.err))
			} else {
				assert.Nil(t, err)
			}
		})
	}
}

func TestRefresherUsesTargetedWrites(t *testing.T) {
	for _, tc := range []struct {
		name   string
		domain string
		event  string
	}{
		{name: "feature create", domain: domain.MsgDomainFeature, event: domain.EventCreate},
		{name: "feature patch", domain: domain.MsgDomainFeature, event: domain.EventPatch},
		{name: "feature delete", domain: domain.MsgDomainFeature, event: domain.EventDelete},
		{name: "segment create", domain: domain.MsgDomainSegment, event: domain.EventCreate},
		{name: "segment patch", domain: domain.MsgDomainSegment, event: domain.EventPatch},
		{name: "segment delete", domain: domain.MsgDomainSegment, event: domain.EventDelete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bulkAdds, removes atomic.Int32
			var featurePatches, featureDeletes, segmentPatches, segmentDeletes atomic.Int32
			flagRepo := mockFlagRepo{
				addFn: func(ctx context.Context, values ...domain.FlagConfig) error {
					bulkAdds.Add(1)
					return nil
				},
				applyFeaturePatchFn: func(ctx context.Context, config domain.FlagConfig, changed ...domain.FeatureFlag) error {
					featurePatches.Add(1)
					if len(changed) != 1 {
						return fmt.Errorf("expected one changed flag, got %d", len(changed))
					}
					return nil
				},
				applyFeatureDeleteFn: func(ctx context.Context, config domain.FlagConfig, identifier string) error {
					featureDeletes.Add(1)
					return nil
				},
				removeFn: func(ctx context.Context, id string) error {
					removes.Add(1)
					return nil
				},
				getFeatureConfigForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.FeatureFlag, bool) {
					return []domain.FeatureFlag{{Feature: "changed"}, {Feature: "other"}}, true
				},
			}
			segmentRepo := mockSegmentRepo{
				addFn: func(ctx context.Context, values ...domain.SegmentConfig) error {
					bulkAdds.Add(1)
					return nil
				},
				applySegmentPatchFn: func(ctx context.Context, config domain.SegmentConfig, changed ...domain.Segment) error {
					segmentPatches.Add(1)
					if len(changed) != 1 {
						return fmt.Errorf("expected one changed segment, got %d", len(changed))
					}
					return nil
				},
				applySegmentDeleteFn: func(ctx context.Context, config domain.SegmentConfig, identifier string) error {
					segmentDeletes.Add(1)
					return nil
				},
				removeFn: func(ctx context.Context, id string) error {
					removes.Add(1)
					return nil
				},
				getSegmentsForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.Segment, bool) {
					return []domain.Segment{{Identifier: "changed"}, {Identifier: "other"}}, true
				},
			}
			client := mockClientService{
				getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
					return clientgen.FeatureConfig{Feature: input.Identifier}, nil
				},
				getSegmentByIdentifier: func(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
					return clientgen.Segment{Identifier: input.Identifier}, nil
				},
			}
			inventory := mockInventoryRepo{
				patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
					return nil
				},
			}
			r := NewRefresher(log.NewNoOpLogger(), mockConfig{}, client, inventory, mockAuthRepo{}, flagRepo, segmentRepo, nil)
			require.NoError(t, r.HandleMessage(context.Background(), domain.SSEMessage{
				Domain: tc.domain, Event: tc.event, Environment: "env", Identifier: "changed",
			}))

			require.Zero(t, bulkAdds.Load(), "refresh must not use the bulk Add path")
			require.Zero(t, removes.Load(), "multi-record delete must not issue a second individual delete")
			expectedFeaturePatches, expectedFeatureDeletes := int32(0), int32(0)
			expectedSegmentPatches, expectedSegmentDeletes := int32(0), int32(0)
			switch {
			case tc.domain == domain.MsgDomainFeature && tc.event != domain.EventDelete:
				expectedFeaturePatches = 1
			case tc.domain == domain.MsgDomainFeature:
				expectedFeatureDeletes = 1
			case tc.event != domain.EventDelete:
				expectedSegmentPatches = 1
			default:
				expectedSegmentDeletes = 1
			}
			require.Equal(t, expectedFeaturePatches, featurePatches.Load())
			require.Equal(t, expectedFeatureDeletes, featureDeletes.Load())
			require.Equal(t, expectedSegmentPatches, segmentPatches.Load())
			require.Equal(t, expectedSegmentDeletes, segmentDeletes.Load())
		})
	}
}

func TestRefresherLastRecordDeleteErrors(t *testing.T) {
	for _, domainName := range []string{domain.MsgDomainFeature, domain.MsgDomainSegment} {
		t.Run(domainName, func(t *testing.T) {
			flagRemoves := 0
			flagRepo := mockFlagRepo{
				removeFn: func(ctx context.Context, id string) error {
					flagRemoves++
					if domainName == domain.MsgDomainSegment || flagRemoves > 1 {
						return errors.New("remove failed")
					}
					return nil
				},
				getFeatureConfigForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.FeatureFlag, bool) {
					return []domain.FeatureFlag{{Feature: "changed"}}, true
				},
			}
			segmentRepo := mockSegmentRepo{
				removeFn: func(ctx context.Context, id string) error { return nil },
				getSegmentsForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.Segment, bool) {
					return []domain.Segment{{Identifier: "changed"}}, true
				},
			}
			r := NewRefresher(log.NewNoOpLogger(), mockConfig{}, mockClientService{}, mockInventoryRepo{}, mockAuthRepo{}, flagRepo, segmentRepo, nil)
			require.Error(t, r.HandleMessage(context.Background(), domain.SSEMessage{
				Domain: domainName, Event: domain.EventDelete, Environment: "env", Identifier: "changed",
			}))
		})
	}
}

type mockConfig struct {
	fetchAndPopulate func(ctx context.Context, inventoryRepo domain.InventoryRepo, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error

	populate func(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error
	// Key returns proxyKey
	key func() string

	// Token returns the authToken that the Config uses to communicate with Harness SaaS
	token func() string

	refreshToken func() (string, error)

	// ClusterIdentifier returns the identifier of the cluster that the Config authenticated against
	clusterIdentifier func() string

	// SetProxyConfig the member
	setProxyConfigFn func(proxyConfig []domain.ProxyConfig)
}

type mockInventoryRepo struct {
	addFn                      func(ctx context.Context, key string, assets map[string]int64) error
	removeFn                   func(ctx context.Context, key string) error
	getFn                      func(ctx context.Context, key string) (map[string]int64, error)
	patchFn                    func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error
	buildAssetListFromConfigFn func(config []domain.ProxyConfig) (map[string]int64, error)
	cleanupFn                  func(ctx context.Context, key string, config []domain.ProxyConfig) ([]domain.SSEMessage, error)
	keyExistsFn                func(ctx context.Context, key string) bool
	getKeysForEnvironmentFn    func(ctx context.Context, env string) (map[string]string, error)
}

func (m mockInventoryRepo) Add(ctx context.Context, key string, assets map[string]int64) error {
	return m.addFn(ctx, key, assets)
}

func (m mockInventoryRepo) Remove(ctx context.Context, key string) error {
	return m.removeFn(ctx, key)
}

func (m mockInventoryRepo) Get(ctx context.Context, key string) (map[string]int64, error) {
	return m.getFn(ctx, key)
}

func (m mockInventoryRepo) Patch(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
	return m.patchFn(ctx, key, patch)
}

func (m mockInventoryRepo) BuildAssetListFromConfig(config []domain.ProxyConfig) (map[string]int64, error) {
	return m.buildAssetListFromConfigFn(config)
}

func (m mockInventoryRepo) Cleanup(ctx context.Context, key string, config []domain.ProxyConfig) ([]domain.SSEMessage, error) {
	return m.cleanupFn(ctx, key, config)
}

func (m mockInventoryRepo) KeyExists(ctx context.Context, key string) bool {
	return m.keyExistsFn(ctx, key)
}

func (m mockInventoryRepo) GetKeysForEnvironment(ctx context.Context, env string) (map[string]string, error) {
	return m.getKeysForEnvironmentFn(ctx, env)
}

func (m mockConfig) FetchAndPopulate(ctx context.Context, inventory domain.InventoryRepo, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error {
	return m.fetchAndPopulate(ctx, inventory, authRepo, flagRepo, segmentRepo)
}

func (m mockConfig) Populate(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error {
	return m.populate(ctx, authRepo, flagRepo, segmentRepo)
}

func (m mockConfig) RefreshToken() (string, error) {
	if m.refreshToken == nil {
		return "", nil
	}
	return m.refreshToken()
}

func (m mockConfig) Key() string {
	return "key"
}
func (m mockConfig) Token() string {
	return "token"
}
func (m mockConfig) ClusterIdentifier() string {
	return "1"
}

func (m mockConfig) SetProxyConfig(proxyConfig []domain.ProxyConfig) {
	m.setProxyConfigFn(proxyConfig)
}

type mockAuthRepo struct {
	addFn                          func(ctx context.Context, values ...domain.AuthConfig) error
	patchAPIConfigForEnvironmentFn func(ctx context.Context, envID, apikey, action string) error
	removeFn                       func(ctx context.Context, id []string) error
	removeAllKeysForEnvironmentFn  func(ctx context.Context, envID string) error
	addAPIConfigsForEnvironmentFn  func(ctx context.Context, envID string, apiKeys []string) error
	getKeysForEnvironmentFn        func(ctx context.Context, envID string) ([]string, error)
}

func (m mockAuthRepo) GetKeysForEnvironment(ctx context.Context, envID string) ([]string, error) {
	return m.getKeysForEnvironmentFn(ctx, envID)
}

func (m mockAuthRepo) AddAPIConfigsForEnvironment(ctx context.Context, envID string, apiKeys []string) error {
	return m.addAPIConfigsForEnvironmentFn(ctx, envID, apiKeys)
}

func (m mockAuthRepo) PatchAPIConfigForEnvironment(ctx context.Context, envID, apikey, action string) error {
	return m.patchAPIConfigForEnvironmentFn(ctx, envID, apikey, action)
}

func (m mockAuthRepo) Remove(ctx context.Context, id []string) error {
	return m.removeFn(ctx, id)
}

func (m mockAuthRepo) RemoveAllKeysForEnvironment(ctx context.Context, envID string) error {
	return m.removeAllKeysForEnvironmentFn(ctx, envID)
}

func (m mockAuthRepo) Add(ctx context.Context, values ...domain.AuthConfig) error {
	return m.addFn(ctx, values...)
}

type mockFlagRepo struct {
	addFn                             func(ctx context.Context, values ...domain.FlagConfig) error
	applyFeaturePatchFn               func(ctx context.Context, config domain.FlagConfig, changed ...domain.FeatureFlag) error
	applyFeatureDeleteFn              func(ctx context.Context, config domain.FlagConfig, identifier string) error
	removeFn                          func(ctx context.Context, id string) error
	removeAllFeaturesForEnvironmentFn func(ctx context.Context, id string) error
	getFeatureConfigForEnvironmentFn  func(ctx context.Context, envID string) ([]domain.FeatureFlag, bool)
}

func (m mockFlagRepo) GetFeatureConfigForEnvironment(ctx context.Context, envID string) ([]domain.FeatureFlag, bool) {
	return m.getFeatureConfigForEnvironmentFn(ctx, envID)
}

func (m mockFlagRepo) RemoveAllFeaturesForEnvironment(ctx context.Context, id string) error {
	return m.removeAllFeaturesForEnvironmentFn(ctx, id)
}

func (m mockFlagRepo) Remove(ctx context.Context, id string) error {
	return m.removeFn(ctx, id)
}
func (m mockFlagRepo) Add(ctx context.Context, values ...domain.FlagConfig) error {
	return m.addFn(ctx, values...)
}

func (m mockFlagRepo) ApplyFeaturePatch(ctx context.Context, config domain.FlagConfig, changed ...domain.FeatureFlag) error {
	if m.applyFeaturePatchFn != nil {
		return m.applyFeaturePatchFn(ctx, config, changed...)
	}
	return m.addFn(ctx, config)
}

func (m mockFlagRepo) ApplyFeatureDelete(ctx context.Context, config domain.FlagConfig, identifier string) error {
	if m.applyFeatureDeleteFn != nil {
		return m.applyFeatureDeleteFn(ctx, config, identifier)
	}
	if err := m.addFn(ctx, config); err != nil {
		return err
	}
	return m.removeFn(ctx, string(domain.NewFeatureConfigKey(config.EnvironmentID, identifier)))
}

type mockSegmentRepo struct {
	addFn                             func(ctx context.Context, values ...domain.SegmentConfig) error
	applySegmentPatchFn               func(ctx context.Context, config domain.SegmentConfig, changed ...domain.Segment) error
	applySegmentDeleteFn              func(ctx context.Context, config domain.SegmentConfig, identifier string) error
	removeFn                          func(ctx context.Context, id string) error
	removeAllSegmentsForEnvironmentFn func(ctx context.Context, envID string) error
	getSegmentsForEnvironmentFn       func(ctx context.Context, envID string) ([]domain.Segment, bool)
}

func (m mockSegmentRepo) GetSegmentsForEnvironment(ctx context.Context, envID string) ([]domain.Segment, bool) {
	return m.getSegmentsForEnvironmentFn(ctx, envID)
}

func (m mockSegmentRepo) Remove(ctx context.Context, id string) error {
	return m.removeFn(ctx, id)
}

func (m mockSegmentRepo) RemoveAllSegmentsForEnvironment(ctx context.Context, id string) error {
	return m.removeAllSegmentsForEnvironmentFn(ctx, id)
}

func (m mockSegmentRepo) Add(ctx context.Context, values ...domain.SegmentConfig) error {
	return m.addFn(ctx, values...)
}

func (m mockSegmentRepo) ApplySegmentPatch(ctx context.Context, config domain.SegmentConfig, changed ...domain.Segment) error {
	if m.applySegmentPatchFn != nil {
		return m.applySegmentPatchFn(ctx, config, changed...)
	}
	return m.addFn(ctx, config)
}

func (m mockSegmentRepo) ApplySegmentDelete(ctx context.Context, config domain.SegmentConfig, identifier string) error {
	if m.applySegmentDeleteFn != nil {
		return m.applySegmentDeleteFn(ctx, config, identifier)
	}
	if err := m.addFn(ctx, config); err != nil {
		return err
	}
	return m.removeFn(ctx, string(domain.NewSegmentKey(config.EnvironmentID, identifier)))
}

type mockClientService struct {
	PageProxyConfigFn                  func(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error)
	FetchFeatureConfigForEnvironmentFn func(ctx context.Context, authToken, envId string) ([]clientgen.FeatureConfig, error)
	FetchSegmentConfigForEnvironmentFn func(ctx context.Context, authToken, envId string) ([]clientgen.Segment, error)
	getFeatureConfigByIdentifier       func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error)
	getSegmentByIdentifier             func(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error)
}

func (c mockClientService) GetFeatureConfigByIdentifier(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
	return c.getFeatureConfigByIdentifier(ctx, input)
}

func (c mockClientService) GetSegmentByIdentifier(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
	return c.getSegmentByIdentifier(ctx, input)
}

func (c mockClientService) FetchSegmentConfigForEnvironment(ctx context.Context, authToken, cluster, envId string) ([]clientgen.Segment, error) {
	return c.FetchSegmentConfigForEnvironmentFn(ctx, authToken, envId)
}

func (c mockClientService) FetchFeatureConfigForEnvironment(ctx context.Context, authToken, cluster, envId string) ([]clientgen.FeatureConfig, error) {
	return c.FetchFeatureConfigForEnvironmentFn(ctx, authToken, envId)
}

func (c mockClientService) AuthenticateProxyKey(ctx context.Context, key string) (domain.AuthenticateProxyKeyResponse, error) {
	//TODO implement me
	panic("implement me")
}

func (c mockClientService) PageProxyConfig(ctx context.Context, input domain.GetProxyConfigInput) ([]domain.ProxyConfig, error) {
	return c.PageProxyConfigFn(ctx, input)
}

func TestUpdateAsset(t *testing.T) {
	tests := []struct {
		name       string
		assets     map[string]int64
		configKey  string
		newVersion int64
		configsKey string
		want       map[string]int64
	}{
		{
			name:       "adds configsKey when missing, sets to 0",
			assets:     map[string]int64{},
			configKey:  "f1",
			newVersion: 5,
			configsKey: "configs",
			want: map[string]int64{
				"configs": 0,
				"f1":      5,
			},
		},
		{
			name:       "configsKey exists, newVersion > oldVersion -> updates configKey",
			assets:     map[string]int64{"configs": 1},
			configKey:  "f1",
			newVersion: 5,
			configsKey: "configs",
			want:       map[string]int64{"configs": 1, "f1": 5},
		},
		{
			name:       "configsKey exists, newVersion <= oldVersion -> no update",
			assets:     map[string]int64{"configs": 10},
			configKey:  "f1",
			newVersion: 5,
			configsKey: "configs",
			want:       map[string]int64{"configs": 10},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updateAsset(tt.assets, tt.configKey, tt.newVersion, tt.configsKey)
			if !reflect.DeepEqual(tt.assets, tt.want) {
				t.Errorf("got %+v, want %+v", tt.assets, tt.want)
			}
		})
	}
}

func Test_addFeatureItems(t *testing.T) {
	var version1 int64 = 3
	var version2 int64 = 7

	tests := []struct {
		name     string
		assets   map[string]int64
		env      string
		features []domain.FeatureFlag
		want     map[string]int64
	}{
		{
			name:   "adds new feature and configsKey",
			assets: map[string]int64{},
			env:    "123",
			features: []domain.FeatureFlag{
				{Feature: "flag1", Version: &version1},
			},
			want: map[string]int64{
				domain.NewFeatureConfigsKey("123").String(): 0,
				// updateAsset only updates configKey if newVersion > configsKey value (0),
				// so here we also expect feature entry
				domain.NewFeatureConfigKey("123", "flag1").String(): 3,
			},
		},
		{
			name: "updates feature if newVersion greater",
			assets: map[string]int64{
				domain.NewFeatureConfigsKey("123").String():         0,
				domain.NewFeatureConfigKey("123", "flag1").String(): 1,
			},
			env: "123",
			features: []domain.FeatureFlag{
				{Feature: "flag1", Version: &version2},
			},
			want: map[string]int64{
				domain.NewFeatureConfigsKey("123").String():         0,
				domain.NewFeatureConfigKey("123", "flag1").String(): version2,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := addFeatureItems(tt.assets, tt.env, tt.features)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRefresher_addSegmentItems(t *testing.T) {
	var version1 int64 = 2
	var version2 int64 = 6

	tests := []struct {
		name     string
		assets   map[string]int64
		env      string
		segments []domain.Segment
		want     map[string]int64
	}{
		{
			name:   "adds new segment and configsKey",
			assets: map[string]int64{},
			env:    "123",
			segments: []domain.Segment{
				{Identifier: "seg1", Version: &version1},
			},
			want: map[string]int64{
				domain.NewSegmentsKey("123").String():        0,
				domain.NewSegmentKey("123", "seg1").String(): 2,
			},
		},
		{
			name: "updates segment if newVersion greater",
			assets: map[string]int64{
				domain.NewSegmentsKey("123").String():        0,
				domain.NewSegmentKey("123", "seg1").String(): 2,
			},
			env: "123",
			segments: []domain.Segment{
				{Identifier: "seg1", Version: &version2},
			},
			want: map[string]int64{
				domain.NewSegmentsKey("123").String():        0,
				domain.NewSegmentKey("123", "seg1").String(): 6,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := addSegmentItems(tt.assets, tt.env, tt.segments)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestReplaceFeatureConfig(t *testing.T) {
	var version1 int64 = 1
	var version2 int64 = 2

	tests := []struct {
		name           string
		initialConfigs []domain.FeatureFlag
		newConfig      domain.FeatureFlag
		expected       []domain.FeatureFlag
	}{
		{
			name: "replaces matching feature",
			initialConfigs: []domain.FeatureFlag{
				{Feature: "featA", Version: &version1},
				{Feature: "featB", Version: &version1},
			},
			newConfig: domain.FeatureFlag{Feature: "featA", Version: &version2},
			expected: []domain.FeatureFlag{
				{Feature: "featA", Version: &version2},
				{Feature: "featB", Version: &version1},
			},
		},
		{
			name: "adding a new feature",
			initialConfigs: []domain.FeatureFlag{
				{Feature: "featA", Version: &version1},
			},
			newConfig: domain.FeatureFlag{Feature: "newFlag", Version: &version1},
			expected: []domain.FeatureFlag{
				{Feature: "featA", Version: &version1},
				{Feature: "newFlag", Version: &version1},
			},
		},
	}

	for _, tt := range tests {
		tt := tt

		t.Run(tt.name, func(t *testing.T) {
			configs := append([]domain.FeatureFlag{}, tt.initialConfigs...) // copy to avoid mutation
			replaceFeatureConfig(tt.newConfig, &configs)
			if !reflect.DeepEqual(configs, tt.expected) {
				t.Errorf("expected %+v, got %+v", tt.expected, configs)
			}
		})
	}
}

func TestReplaceSegmentConfig(t *testing.T) {
	var version1 int64 = 1
	var version2 int64 = 2

	tests := []struct {
		name           string
		initialConfigs []domain.Segment
		newConfig      domain.Segment
		expected       []domain.Segment
	}{
		{
			name: "replaces matching segment",
			initialConfigs: []domain.Segment{
				{Identifier: "featA", Version: &version1},
				{Identifier: "featB", Version: &version1},
			},
			newConfig: domain.Segment{Identifier: "featA", Version: &version2},
			expected: []domain.Segment{
				{Identifier: "featA", Version: &version2},
				{Identifier: "featB", Version: &version1},
			},
		},
		{
			name: "adding a new segment",
			initialConfigs: []domain.Segment{
				{Identifier: "featA", Version: &version1},
			},
			newConfig: domain.Segment{Identifier: "newSegment", Version: &version1},
			expected: []domain.Segment{
				{Identifier: "featA", Version: &version1},
				{Identifier: "newSegment", Version: &version1},
			},
		},
	}

	for _, tt := range tests {
		tt := tt

		t.Run(tt.name, func(t *testing.T) {
			configs := append([]domain.Segment{}, tt.initialConfigs...) // copy to avoid mutation
			replaceSegmentConfig(tt.newConfig, &configs)
			if !reflect.DeepEqual(configs, tt.expected) {
				t.Errorf("expected %+v, got %+v", tt.expected, configs)
			}
		})
	}
}

func TestIsRetryableError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{name: "nil error", err: nil, expected: false},
		{name: "bad request", err: errors.New("bad request"), expected: true},
		{name: "not found", err: errors.New("ErrNotFound"), expected: true},
		{name: "wrapped bad request", err: fmt.Errorf("failed to get segment by identifier: %w", errors.New("bad request")), expected: true},
		{name: "wrapped not found", err: fmt.Errorf("some context: %w", errors.New("ErrNotFound")), expected: true},
		{name: "other error", err: errors.New("connection refused"), expected: false},
		{name: "internal error", err: errors.New("ErrInternal"), expected: true},
		{name: "wrapped transport error", err: fmt.Errorf("%w: %s", errors.New("ErrInternal"), "read: connection reset by peer"), expected: true},
		{name: "unauthorized", err: errors.New("ErrUnauthorized"), expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isRetryableError(tt.err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestRefresher_RetryQueueOnRetryableError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	retryQueue := NewRetryQueue(log.NewNoOpLogger(), ctx,
		WithInitialDelay(10*time.Millisecond),
		WithTickerInterval(5*time.Millisecond),
	)
	defer retryQueue.Close()

	flagRepo := mockFlagRepo{
		addFn:    func(ctx context.Context, values ...domain.FlagConfig) error { return nil },
		removeFn: func(ctx context.Context, id string) error { return nil },
		getFeatureConfigForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.FeatureFlag, bool) {
			return []domain.FeatureFlag{}, true
		},
	}
	segmentRepo := mockSegmentRepo{
		addFn:    func(ctx context.Context, values ...domain.SegmentConfig) error { return nil },
		removeFn: func(ctx context.Context, id string) error { return nil },
		getSegmentsForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.Segment, bool) {
			return []domain.Segment{}, true
		},
	}
	config := mockConfig{
		populate: func(ctx context.Context, authRepo domain.AuthRepo, flagRepo domain.FlagRepo, segmentRepo domain.SegmentRepo) error {
			return nil
		},
		setProxyConfigFn: func(proxyConfig []domain.ProxyConfig) {},
	}
	inventoryRepo := mockInventoryRepo{
		patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
			return nil
		},
	}
	authRepo := mockAuthRepo{}

	t.Run("feature patch with bad request enqueues and returns nil", func(t *testing.T) {
		clientSvc := mockClientService{
			getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
				return clientgen.FeatureConfig{}, errors.New("bad request")
			},
		}

		r := NewRefresher(log.NewNoOpLogger(), config, clientSvc, inventoryRepo, authRepo, flagRepo, segmentRepo, retryQueue)
		err := r.HandleMessage(ctx, domain.SSEMessage{
			Domain:      domain.MsgDomainFeature,
			Event:       domain.EventPatch,
			Environment: "env1",
			Identifier:  "flag1",
		})

		assert.Nil(t, err, "should return nil for retryable error")

		retryQueue.mu.Lock()
		_, enqueued := retryQueue.inQueue["flag:env1:flag1"]
		retryQueue.mu.Unlock()
		assert.True(t, enqueued, "item should be enqueued for retry")
	})

	t.Run("segment patch with not found enqueues and returns nil", func(t *testing.T) {
		clientSvc := mockClientService{
			getSegmentByIdentifier: func(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
				return clientgen.Segment{}, errors.New("ErrNotFound")
			},
		}

		r := NewRefresher(log.NewNoOpLogger(), config, clientSvc, inventoryRepo, authRepo, flagRepo, segmentRepo, retryQueue)
		err := r.HandleMessage(ctx, domain.SSEMessage{
			Domain:      domain.MsgDomainSegment,
			Event:       domain.EventPatch,
			Environment: "env2",
			Identifier:  "seg1",
		})

		assert.Nil(t, err, "should return nil for retryable error")

		retryQueue.mu.Lock()
		_, enqueued := retryQueue.inQueue["target-segment:env2:seg1"]
		retryQueue.mu.Unlock()
		assert.True(t, enqueued, "item should be enqueued for retry")
	})

	t.Run("feature patch with internal error enqueues and returns nil", func(t *testing.T) {
		calls := 0
		clientSvc := mockClientService{
			getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
				calls++
				return clientgen.FeatureConfig{}, errors.New("ErrInternal")
			},
		}

		r := NewRefresher(log.NewNoOpLogger(), config, clientSvc, inventoryRepo, authRepo, flagRepo, segmentRepo, retryQueue)
		err := r.HandleMessage(ctx, domain.SSEMessage{
			Domain:      domain.MsgDomainFeature,
			Event:       domain.EventPatch,
			Environment: "env4",
			Identifier:  "flag3",
		})

		assert.Nil(t, err, "should return nil for retryable error")
		assert.Equal(t, 2, calls, "should fetch once and retry once after refreshing the token")

		retryQueue.mu.Lock()
		_, enqueued := retryQueue.inQueue["flag:env4:flag3"]
		retryQueue.mu.Unlock()
		assert.True(t, enqueued, "item should be enqueued for retry")
	})

	t.Run("feature retry success forwards the original message", func(t *testing.T) {
		var calls atomic.Int32
		clientSvc := mockClientService{
			getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
				if calls.Add(1) <= 2 {
					return clientgen.FeatureConfig{}, errors.New("ErrInternal")
				}
				return clientgen.FeatureConfig{Feature: "flag5"}, nil
			},
		}
		forwarded := make(chan domain.SSEMessage, 1)
		onSuccess := messageHandlerFn(func(ctx context.Context, msg domain.SSEMessage) error {
			forwarded <- msg
			return nil
		})
		msg := domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventPatch, Environment: "env5", Identifier: "flag5"}

		r := NewRefresher(log.NewNoOpLogger(), config, clientSvc, inventoryRepo, authRepo, flagRepo, segmentRepo, retryQueue, WithRetrySuccessHandler(onSuccess))
		assert.Nil(t, r.HandleMessage(ctx, msg))

		select {
		case got := <-forwarded:
			assert.Equal(t, msg, got)
		case <-time.After(time.Second):
			t.Fatal("message was not forwarded after the retry succeeded")
		}
	})

	t.Run("feature patch with non-retryable error returns error", func(t *testing.T) {
		clientSvc := mockClientService{
			getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
				return clientgen.FeatureConfig{}, errors.New("ErrUnauthorized")
			},
		}

		r := NewRefresher(log.NewNoOpLogger(), config, clientSvc, inventoryRepo, authRepo, flagRepo, segmentRepo, retryQueue)
		err := r.HandleMessage(ctx, domain.SSEMessage{
			Domain:      domain.MsgDomainFeature,
			Event:       domain.EventPatch,
			Environment: "env3",
			Identifier:  "flag2",
		})

		assert.NotNil(t, err, "non-retryable error should be returned")
	})
}

type messageHandlerFn func(ctx context.Context, msg domain.SSEMessage) error

func (f messageHandlerFn) HandleMessage(ctx context.Context, msg domain.SSEMessage) error {
	return f(ctx, msg)
}

func TestRefresher_HungFetchTimesOut(t *testing.T) {
	flagRepo := mockFlagRepo{
		addFn: func(ctx context.Context, values ...domain.FlagConfig) error { return nil },
		getFeatureConfigForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.FeatureFlag, bool) {
			return []domain.FeatureFlag{}, true
		},
	}
	segmentRepo := mockSegmentRepo{
		addFn: func(ctx context.Context, values ...domain.SegmentConfig) error { return nil },
		getSegmentsForEnvironmentFn: func(ctx context.Context, envID string) ([]domain.Segment, bool) {
			return []domain.Segment{}, true
		},
	}
	inventoryRepo := mockInventoryRepo{
		patchFn: func(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error {
			return nil
		},
	}

	hungFlags := map[string]bool{"hung-flag": true}
	clientSvc := mockClientService{
		getFeatureConfigByIdentifier: func(ctx context.Context, input domain.GetFeatureConfigsByIdentifierInput) (clientgen.FeatureConfig, error) {
			if hungFlags[input.Identifier] {
				<-ctx.Done()
				return clientgen.FeatureConfig{}, ctx.Err()
			}
			return clientgen.FeatureConfig{Feature: input.Identifier}, nil
		},
		getSegmentByIdentifier: func(ctx context.Context, input domain.GetSegmentByIdentifierInput) (clientgen.Segment, error) {
			<-ctx.Done()
			return clientgen.Segment{}, ctx.Err()
		},
	}

	r := NewRefresher(log.NewNoOpLogger(), mockConfig{}, clientSvc, inventoryRepo, mockAuthRepo{}, flagRepo, segmentRepo, nil)
	r.fetchTimeout = 20 * time.Millisecond

	handle := func(msg domain.SSEMessage) error {
		done := make(chan error, 1)
		go func() { done <- r.HandleMessage(context.Background(), msg) }()
		select {
		case err := <-done:
			return err
		case <-time.After(2 * time.Second):
			t.Fatalf("HandleMessage blocked on a hung fetch for %s %s", msg.Domain, msg.Identifier)
			return nil
		}
	}

	err := handle(domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventPatch, Environment: "env1", Identifier: "hung-flag"})
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	err = handle(domain.SSEMessage{Domain: domain.MsgDomainFeature, Event: domain.EventPatch, Environment: "env1", Identifier: "next-flag"})
	assert.NoError(t, err, "the next event should be processed after a hung fetch times out")

	err = handle(domain.SSEMessage{Domain: domain.MsgDomainSegment, Event: domain.EventPatch, Environment: "env1", Identifier: "hung-segment"})
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}
