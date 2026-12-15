package proxyservice

import (
	"context"
	"errors"
	"testing"

	"github.com/harness/ff-proxy/v2/cache"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/hash"
	"github.com/harness/ff-proxy/v2/log"
	"github.com/harness/ff-proxy/v2/repository"
	"github.com/stretchr/testify/assert"
)

//type fileSystem struct {
//	path string
//}
//
//func (f fileSystem) Open(name string) (fs.File, error) {
//	file, err := os.Open(name)
//	if err != nil {
//		return nil, err
//	}
//	return file, nil
//}
//
//type benchmarkConfig struct {
//	config      config.Config
//	numFeatures int
//	numTargets  int
//	numSegments int
//	numAPIKeys  int
//}
//
//func getAllBenchmarkConfig() benchmarkConfig {
//	dir := fmt.Sprintf("../config/bench-test")
//	fileSystem := fileSystem{path: dir}
//
//	lc, err := local.NewConfig(fileSystem)
//	if err != nil {
//		panic(err)
//	}
//
//	return benchmarkConfig{
//		config: lc,
//	}
//
//}
//
//func getConfigByEnv(envID string, b *testing.B) benchmarkConfig {
//	dir := fmt.Sprintf("../config/bench-test/env-%s", envID)
//	fileSystem := fileSystem{path: dir}
//
//	lc, err := local.NewConfig(fileSystem)
//	if err != nil {
//		b.Fatalf("failed to load config: %s", err)
//	}
//
//	return benchmarkConfig{
//		config: lc,
//	}
//
//}
//
//func setupService(cfg benchmarkConfig, b *testing.B) ProxyService {
//	cache := cache.NewMemCache()
//
//	featureRepo := repository.NewFeatureFlagRepo(cache)
//	segmentRepo := repository.NewSegmentRepo(cache)
//	targetRepo := repository.NewTargetRepo(cache)
//
//	err := cfg.config.Populate(context.Background(), nil, featureRepo, segmentRepo)
//	if err != nil {
//		b.Fatal(err)
//	}
//
//	authFn := func(key string) (domain.Token, error) {
//		return domain.Token{}, nil
//	}
//
//	cacheHealthFn := func(ctx context.Context) error {
//		return nil
//	}
//
//	// Client service isn't used by the methods we benchmark so we can get away
//	// with making it nil
//	return NewService(Config{
//		Logger:        log.NewNoOpContextualLogger(),
//		FeatureRepo:   featureRepo,
//		TargetRepo:    targetRepo,
//		SegmentRepo:   segmentRepo,
//		CacheHealthFn: cacheHealthFn,
//		AuthFn:        authFn,
//		Offline:       true,
//		Hasher:        hash.NewSha256(),
//	})
//}
//
//type benchmark struct {
//	envID string
//	cfg   benchmarkConfig
//}
//
//type benchmarks []benchmark

//func (b benchmarks) Len() int {
//	return len(b)
//}
//
//func (b benchmarks) Swap(i, j int) {
//	b[i], b[j] = b[j], b[i]
//}
//
//func (b benchmarks) Less(i, j int) bool {
//	iEnvID := b[i].envID
//	jEnvID := b[j].envID
//
//	iFlagKey := domain.NewFeatureConfigKey(iEnvID, "i")
//	jFlagKey := domain.NewFeatureConfigKey(jEnvID, "j")
//
//	iFeatures := b[i].cfg.features[iFlagKey].([]domain.FeatureConfig)
//	jFeatures := b[j].cfg.features[jFlagKey].([]domain.FeatureConfig)
//
//	if len(iFeatures) != len(jFeatures) {
//		return len(iFeatures) < len(jFeatures)
//	}
//
//	iSegKey := domain.NewSegmentKey(iEnvID, "i")
//	jSegKey := domain.NewSegmentKey(jEnvID, "j")
//
//	iSegments := b[i].cfg.segments[iSegKey].([]domain.Segment)
//	jSegments := b[j].cfg.segments[jSegKey].([]domain.Segment)
//
//	if len(iSegments) != len(jSegments) {
//		return len(iSegments) < len(jSegments)
//	}
//
//	iTargetKey := domain.NewTargetKey(iEnvID, "i")
//	jTargetKey := domain.NewTargetKey(jEnvID, "j")
//
//	iTargets := b[i].cfg.targets[iTargetKey].([]domain.Target)
//	jTargets := b[j].cfg.targets[jTargetKey].([]domain.Target)
//
//	return len(iTargets) < len(jTargets)
//}

//func makeBenchmarks() benchmarks {
//	var bms benchmarks = []benchmark{}
//	cfg := getAllBenchmarkConfig()
//
//	environmets := []string{}
//	for key := range cfg.features {
//		envID := strings.TrimSuffix(strings.TrimPrefix(string(key), "env-"), "-feature-config")
//		environmets = append(environmets, envID)
//	}
//
//	for _, env := range environmets {
//		b := benchmark{
//			envID: env,
//			cfg:   cfg,
//		}
//		bms = append(bms, b)
//	}
//
//	sort.Sort(bms)
//	return bms
//}
//
//func BenchmarkFeatureConfig(b *testing.B) {
//	benchmarks := makeBenchmarks()
//
//	for _, bm := range benchmarks {
//		bm := bm
//
//		featureSlice := bm.cfg.features[domain.NewFeatureConfigsKey(bm.envID)].([]domain.FeatureConfig)
//		segmentsSlice := bm.cfg.segments[domain.NewSegmentsKey(bm.envID)].([]domain.Segment)
//		targetsSlice := bm.cfg.targets[domain.NewTargetsKey(bm.envID)].([]domain.Target)
//
//		numFeatures := len(featureSlice)
//		numSegments := len(segmentsSlice)
//		numTargets := len(targetsSlice)
//
//		name := fmt.Sprintf("env-%s, NumFeatures=%d, NumSegments=%d, NumTargets=%d", bm.envID, numFeatures, numSegments, numTargets)
//
//		cfg := getConfigByEnv(bm.envID, b)
//		service := setupService(cfg, b)
//		ctx := context.Background()
//		req := domain.FeatureConfigRequest{
//			EnvironmentID: bm.envID,
//		}
//
//		b.Run(name, func(b *testing.B) {
//			for i := 0; i < b.N; i++ {
//				_, err := service.FeatureConfig(ctx, req)
//				if err != nil {
//					b.Error(err)
//				}
//			}
//		})
//	}
//}
//
//func BenchmarkFeatureConfigByIdentifier(b *testing.B) {
//	benchmarks := makeBenchmarks()
//
//	for _, bm := range benchmarks {
//		bm := bm
//
//		name := fmt.Sprintf("env-%s, NumFeatures=%d, NumSegments=%d, NumTargets=%d", 1, 1, 1, 1)
//
//		identifier := fmt.Sprintf("feature-%d", 1)
//
//		cfg := getConfigByEnv(bm.envID, b)
//		service := setupService(cfg, b)
//		ctx := context.Background()
//		req := domain.FeatureConfigByIdentifierRequest{
//			EnvironmentID: bm.envID,
//			Identifier:    identifier,
//		}
//
//		b.Run(name, func(b *testing.B) {
//			for i := 0; i < b.N; i++ {
//				_, err := service.FeatureConfigByIdentifier(ctx, req)
//				if err != nil {
//					b.Error(err)
//				}
//			}
//		})
//	}
//}
//
//func BenchmarkTargetSegments(b *testing.B) {
//	benchmarks := makeBenchmarks()
//
//	for _, bm := range benchmarks {
//		bm := bm
//
//		name := fmt.Sprintf("env-%s, NumFeatures=%d, NumSegments=%d, NumTargets=%d")
//
//		cfg := getConfigByEnv(bm.envID, b)
//		service := setupService(cfg, b)
//		ctx := context.Background()
//		req := domain.TargetSegmentsRequest{
//			EnvironmentID: bm.envID,
//		}
//
//		b.Run(name, func(b *testing.B) {
//			for i := 0; i < b.N; i++ {
//				_, err := service.TargetSegments(ctx, req)
//				if err != nil {
//					b.Error(err)
//				}
//			}
//		})
//	}
//}
//
//func BenchmarkTargetSegmentsByIdentifier(b *testing.B) {
//	benchmarks := makeBenchmarks()
//
//	for _, bm := range benchmarks {
//		bm := bm
//
//		name := fmt.Sprintf("env-%s, NumFeatures=%d, NumSegments=%d, NumTargets=%d")
//
//		identifier := fmt.Sprintf("segment-%d", 1)
//
//		cfg := getConfigByEnv(bm.envID, b)
//		service := setupService(cfg, b)
//		ctx := context.Background()
//		req := domain.TargetSegmentsByIdentifierRequest{
//			EnvironmentID: bm.envID,
//			Identifier:    identifier,
//		}
//
//		b.Run(name, func(b *testing.B) {
//			for i := 0; i < b.N; i++ {
//				_, err := service.TargetSegmentsByIdentifier(ctx, req)
//				if err != nil {
//					b.Error(err)
//				}
//			}
//		})
//	}
//}
//
//func BenchmarkEvaluations(b *testing.B) {
//	benchmarks := makeBenchmarks()
//
//	for _, bm := range benchmarks {
//		bm := bm
//
//		name := fmt.Sprintf("env-%s, NumFeatures=%d, NumSegments=%d, NumTargets=%d", "", 1, 1, 1)
//
//		identifier := fmt.Sprintf("target-%d", 1)
//
//		cfg := getConfigByEnv(bm.envID, b)
//		service := setupService(cfg, b)
//		ctx := context.Background()
//		req := domain.EvaluationsRequest{
//			EnvironmentID:    bm.envID,
//			TargetIdentifier: identifier,
//		}
//
//		b.Run(name, func(b *testing.B) {
//			for i := 0; i < b.N; i++ {
//				_, err := service.Evaluations(ctx, req)
//				if err != nil {
//					b.Error(err)
//				}
//			}
//		})
//	}
//}
//
//func BenchmarkEvaluationsByFeature(b *testing.B) {
//	benchmarks := makeBenchmarks()
//
//	for _, bm := range benchmarks {
//		bm := bm
//
//		name := fmt.Sprintf("env-%s, NumFeatures=%d, NumSegments=%d, NumTargets=%d", bm.envID, 1, 1, 1)
//
//		rand.Seed(time.Now().Unix())
//		target := fmt.Sprintf("target-%d", 1)
//		feature := fmt.Sprintf("feature-%d", 1)
//
//		cfg := getConfigByEnv(bm.envID, b)
//		service := setupService(cfg, b)
//		ctx := context.Background()
//		req := domain.EvaluationsByFeatureRequest{
//			EnvironmentID:     bm.envID,
//			TargetIdentifier:  target,
//			FeatureIdentifier: feature,
//		}
//
//		b.Run(name, func(b *testing.B) {
//			for i := 0; i < b.N; i++ {
//				_, err := service.EvaluationsByFeature(ctx, req)
//				if err != nil {
//					b.Error(err)
//				}
//			}
//		})
//	}
//}

type mockSegmentRepo struct {
	getFn           func() ([]domain.Segment, error)
	getIdentifierFn func() (domain.Segment, error)
}

func (m mockSegmentRepo) Get(ctx context.Context, environmentID string) ([]domain.Segment, error) {
	return m.getFn()
}

func (m mockSegmentRepo) GetByIdentifier(ctx context.Context, environmentID string, identifier string) (domain.Segment, error) {
	return m.getIdentifierFn()
}

func Test_makeSegmentMap(t *testing.T) {
	fooSegment := domain.Segment{Identifier: "foo"}
	fooSegment2 := domain.Segment{Identifier: "foo"}
	barSegment := domain.Segment{Identifier: "bar"}

	type mocks struct {
		segmentRepo mockSegmentRepo
	}

	type expected struct {
		segmentMap map[string]*domain.Segment
	}

	testCases := map[string]struct {
		mocks    mocks
		expected expected
	}{
		"Given I have a segment repo that error": {
			mocks: mocks{
				segmentRepo: mockSegmentRepo{
					getFn: func() ([]domain.Segment, error) {
						return []domain.Segment{}, errors.New("foo")
					},
				},
			},
			expected: expected{
				segmentMap: nil,
			},
		},
		"Given I have a segment repo that returns no segments": {
			mocks: mocks{
				segmentRepo: mockSegmentRepo{
					getFn: func() ([]domain.Segment, error) {
						return []domain.Segment{}, nil
					},
				},
			},
			expected: expected{
				segmentMap: nil,
			},
		},
		"Given I have a segment repo that returns one segment": {
			mocks: mocks{
				segmentRepo: mockSegmentRepo{
					getFn: func() ([]domain.Segment, error) {
						return []domain.Segment{
							fooSegment,
						}, nil
					},
				},
			},
			expected: expected{
				segmentMap: map[string]*domain.Segment{
					"foo": &fooSegment,
				},
			},
		},
		"Given I have a segment repo that returns two segments with the same identifier": {
			mocks: mocks{
				segmentRepo: mockSegmentRepo{
					getFn: func() ([]domain.Segment, error) {
						return []domain.Segment{
							fooSegment,
							fooSegment2,
						}, nil
					},
				},
			},
			expected: expected{
				segmentMap: map[string]*domain.Segment{
					"foo": &fooSegment2,
				},
			},
		},
		"Given I have a segment repo that returns two segments with different identifiers": {
			mocks: mocks{
				segmentRepo: mockSegmentRepo{
					getFn: func() ([]domain.Segment, error) {
						return []domain.Segment{
							fooSegment,
							barSegment,
						}, nil
					},
				},
			},
			expected: expected{
				segmentMap: map[string]*domain.Segment{
					"foo": &fooSegment,
					"bar": &barSegment,
				},
			},
		},
	}

	for desc, tc := range testCases {
		desc := desc
		tc := tc

		t.Run(desc, func(t *testing.T) {
			ctx := context.Background()

			s := Service{
				logger:      log.NewNoOpContextualLogger(),
				segmentRepo: tc.mocks.segmentRepo,
			}

			actual := s.makeSegmentMap(ctx, "foo")

			assert.Equal(t, len(tc.expected.segmentMap), len(actual))
			assert.Equal(t, tc.expected.segmentMap, actual)
		})
	}
}

func TestServiceStreamValidatesTokenEnvironment(t *testing.T) {
	const (
		apiKey        = "apikey1"
		environmentID = "env-a"
	)

	hasher := hash.NewSha256()
	authRepo := repository.NewAuthRepo(cache.NewMemCache())
	if err := authRepo.Add(context.Background(), domain.AuthConfig{
		APIKey:        domain.NewAuthAPIKey(hasher.Hash(apiKey)),
		EnvironmentID: environmentID,
	}); err != nil {
		t.Fatal(err)
	}

	connectedEnvironment := ""
	service := NewService(Config{
		Logger:            log.NewNoOpContextualLogger(),
		AuthRepo:          authRepo,
		Hasher:            hasher,
		HealthySaasStream: func() bool { return true },
		SDKStreamConnected: func(envID string) {
			connectedEnvironment = envID
		},
	})

	testCases := []struct {
		name            string
		claims          *domain.Claims
		expectedChannel string
		expectedError   error
	}{
		{
			name:            "matching claims",
			claims:          &domain.Claims{Environment: environmentID},
			expectedChannel: environmentID,
		},
		{
			name:          "mismatched claims",
			claims:        &domain.Claims{Environment: "env-b"},
			expectedError: ErrUnauthorised,
		},
		{
			name:            "auth bypass has no claims",
			expectedChannel: environmentID,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			connectedEnvironment = ""
			response, err := service.Stream(context.Background(), domain.StreamRequest{
				APIKey: apiKey,
				Claims: tc.claims,
			})

			if tc.expectedError != nil {
				if !errors.Is(err, tc.expectedError) {
					t.Fatalf("expected %v, got %v", tc.expectedError, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			assert.Equal(t, tc.expectedChannel, response.GripChannel)
			assert.Equal(t, tc.expectedChannel, connectedEnvironment)
		})
	}
}
