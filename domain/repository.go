package domain

import (
	"context"
)

// KeyRepo the interface for keyRepository.
type InventoryRepo interface {
	Add(ctx context.Context, key string, assets map[string]int64) error
	Remove(ctx context.Context, key string) error
	Get(ctx context.Context, key string) (map[string]int64, error)
	Patch(ctx context.Context, key string, patch func(assets map[string]int64) (map[string]int64, error)) error
	BuildAssetListFromConfig(config []ProxyConfig) (map[string]int64, error)
	Cleanup(ctx context.Context, key string, config []ProxyConfig) ([]SSEMessage, error)
	KeyExists(ctx context.Context, key string) bool
	GetKeysForEnvironment(ctx context.Context, env string) (map[string]string, error)
}

// AuthRepo is the interface for the AuthRepository
type AuthRepo interface {
	Add(ctx context.Context, config ...AuthConfig) error
	AddAPIConfigsForEnvironment(ctx context.Context, envID string, apiKeys []string) error
	Remove(ctx context.Context, id []string) error
	RemoveAllKeysForEnvironment(ctx context.Context, envID string) error
	GetKeysForEnvironment(ctx context.Context, envID string) ([]string, error)
	PatchAPIConfigForEnvironment(ctx context.Context, envID, apikey, action string) error
}

// FlagRepo is the interface for the FlagRepository
type FlagRepo interface {
	Add(ctx context.Context, config ...FlagConfig) error
	ApplyFeaturePatch(ctx context.Context, config FlagConfig, changed ...FeatureFlag) error
	ApplyFeatureDelete(ctx context.Context, config FlagConfig, identifier string) error
	Remove(ctx context.Context, key string) error
	RemoveAllFeaturesForEnvironment(ctx context.Context, id string) error
	GetFeatureConfigForEnvironment(ctx context.Context, envID string) ([]FeatureFlag, bool)
}

// SegmentRepo is the interface for the SegmentRepository
type SegmentRepo interface {
	Add(ctx context.Context, config ...SegmentConfig) error
	ApplySegmentPatch(ctx context.Context, config SegmentConfig, changed ...Segment) error
	ApplySegmentDelete(ctx context.Context, config SegmentConfig, identifier string) error
	Remove(ctx context.Context, identifier string) error
	RemoveAllSegmentsForEnvironment(ctx context.Context, id string) error
	GetSegmentsForEnvironment(ctx context.Context, envID string) ([]Segment, bool)
}
