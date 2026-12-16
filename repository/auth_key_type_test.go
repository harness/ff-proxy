package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/harness/ff-proxy/v2/cache"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/assert"
)

type keyTypeErrorCache struct {
	cache.Cache
}

func (c keyTypeErrorCache) Set(ctx context.Context, key string, value interface{}) error {
	if key == domain.NewAuthTypeKey(domain.NewAuthAPIKey("hash")) {
		return errors.New("set failed")
	}
	return c.Cache.Set(ctx, key, value)
}

func (c keyTypeErrorCache) Delete(ctx context.Context, key string) error {
	if key == domain.NewAuthTypeKey(domain.NewAuthAPIKey("hash")) {
		return errors.New("delete failed")
	}
	return c.Cache.Delete(ctx, key)
}

type deleteErrorCache struct {
	cache.Cache
}

func (c deleteErrorCache) Delete(context.Context, string) error {
	return errors.New("delete failed")
}

func TestAuthRepoKeyTypeErrors(t *testing.T) {
	ctx := context.Background()
	key := domain.NewAuthAPIKey("hash")
	repo := NewAuthRepo(keyTypeErrorCache{Cache: cache.NewMemCache()})

	err := repo.Add(ctx, domain.AuthConfig{APIKey: key, EnvironmentID: "env", KeyType: domain.APIKeyTypeServer})
	assert.ErrorContains(t, err, "failed to add authConfig(s)")

	assert.Error(t, repo.Remove(ctx, []string{string(key)}))
}

func TestInventoryDeleteAssetError(t *testing.T) {
	inventory := InventoryRepo{cache: deleteErrorCache{Cache: cache.NewMemCache()}}
	assert.Error(t, inventory.deleteAsset(context.Background(), "hash"))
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
