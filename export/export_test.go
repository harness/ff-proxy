package export

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/harness/ff-proxy/v2/cache"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/log"
	"github.com/harness/ff-proxy/v2/repository"
	"github.com/stretchr/testify/assert"
)

type failingGetCache struct {
	cache.Cache
}

func (f failingGetCache) Get(ctx context.Context, key string, value interface{}) error {
	return errors.New("cache read failed")
}

func TestPersistWritesTypedOfflineKeys(t *testing.T) {
	ctx := context.Background()
	sharedCache := cache.NewMemCache()
	authRepo := repository.NewAuthRepo(sharedCache)
	key := domain.NewAuthAPIKey("hash")
	assert.NoError(t, authRepo.Add(ctx, domain.AuthConfig{APIKey: key, EnvironmentID: "env", KeyType: domain.APIKeyTypeServer}))
	logger, err := log.NewStructuredLogger("ERROR")
	assert.NoError(t, err)
	configDir := t.TempDir() + "/config"
	service := NewService(
		logger,
		repository.NewFeatureFlagRepo(sharedCache),
		repository.NewTargetRepo(sharedCache, log.NewNoOpLogger()),
		repository.NewSegmentRepo(sharedCache),
		authRepo,
		map[domain.AuthAPIKey]string{key: "env"},
		configDir,
	)

	assert.NoError(t, service.Persist(ctx))
	content, err := os.ReadFile(configDir + "/env-env/auth_config.json")
	assert.NoError(t, err)
	var keys []domain.AuthKey
	assert.NoError(t, json.Unmarshal(content, &keys))
	assert.Equal(t, []domain.AuthKey{{Key: "hash", Type: domain.APIKeyTypeServer}}, keys)
}

func TestPersistRejectsKeyTypeCacheFailure(t *testing.T) {
	sharedCache := cache.NewMemCache()
	logger, err := log.NewStructuredLogger("ERROR")
	assert.NoError(t, err)
	service := NewService(
		logger,
		repository.NewFeatureFlagRepo(sharedCache),
		repository.NewTargetRepo(sharedCache, log.NewNoOpLogger()),
		repository.NewSegmentRepo(sharedCache),
		repository.NewAuthRepo(failingGetCache{Cache: sharedCache}),
		map[domain.AuthAPIKey]string{domain.NewAuthAPIKey("hash"): "env"},
		t.TempDir()+"/config",
	)

	assert.ErrorContains(t, service.Persist(context.Background()), "cache read failed")
}
