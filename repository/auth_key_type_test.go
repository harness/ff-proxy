package repository

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/harness/ff-proxy/v2/cache"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/assert"
)

type setErrorCache struct {
	cache.Cache
}

func (s setErrorCache) Set(ctx context.Context, key string, value interface{}) error {
	return errors.New("set failed")
}

type deleteTypeErrorCache struct {
	cache.Cache
}

func (d deleteTypeErrorCache) Delete(ctx context.Context, key string) error {
	if strings.HasPrefix(key, "auth-type-") {
		return errors.New("delete type failed")
	}
	return d.Cache.Delete(ctx, key)
}

func TestAuthRepoTypeWriteAndDeleteErrors(t *testing.T) {
	ctx := context.Background()
	key := domain.NewAuthAPIKey("hash")
	writeRepo := NewAuthRepo(setErrorCache{Cache: cache.NewMemCache()})
	assert.ErrorContains(t, writeRepo.Add(ctx, domain.AuthConfig{APIKey: key, KeyType: domain.APIKeyTypeServer}), "set failed")

	sharedCache := cache.NewMemCache()
	assert.NoError(t, sharedCache.Set(ctx, string(key), "env"))
	assert.NoError(t, sharedCache.Set(ctx, domain.NewAuthTypeKey(key), domain.APIKeyTypeServer))
	deleteRepo := NewAuthRepo(deleteTypeErrorCache{Cache: sharedCache})
	assert.ErrorContains(t, deleteRepo.Remove(ctx, []string{string(key)}), "delete type failed")
}

func TestInventoryDeleteAssetRemovesCompanionType(t *testing.T) {
	ctx := context.Background()
	cache := cache.NewMemCache()
	inventory := InventoryRepo{cache: cache}
	key := domain.NewAuthAPIKey("hash")
	assert.NoError(t, cache.Set(ctx, string(key), "value"))
	assert.NoError(t, cache.Set(ctx, domain.NewAuthTypeKey(key), "server"))

	assert.NoError(t, inventory.deleteAsset(ctx, string(key)))
	var value interface{}
	assert.Error(t, cache.Get(ctx, string(key), &value))
	assert.Error(t, cache.Get(ctx, domain.NewAuthTypeKey(key), &value))
}

func TestAuthRepoKeyTypeLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := NewAuthRepo(cache.NewMemCache())
	key := domain.NewAuthAPIKey("hash")
	assert.NoError(t, repo.Add(ctx, domain.AuthConfig{APIKey: key, EnvironmentID: "env", KeyType: domain.APIKeyTypeServer}))

	keyType, err := repo.GetKeyType(ctx, key)
	assert.NoError(t, err)
	assert.Equal(t, domain.APIKeyTypeServer, keyType)

	// A replayed legacy event must not erase a type learned from typed config.
	assert.NoError(t, repo.Add(ctx, domain.AuthConfig{APIKey: key, EnvironmentID: "env"}))
	keyType, err = repo.GetKeyType(ctx, key)
	assert.NoError(t, err)
	assert.Equal(t, domain.APIKeyTypeServer, keyType)

	assert.NoError(t, repo.AddAPIConfigsForEnvironment(ctx, "env", []string{string(key)}))
	assert.NoError(t, repo.RemoveAllKeysForEnvironment(ctx, "env"))
	_, err = repo.GetKeyType(ctx, key)
	assert.Error(t, err)
}
