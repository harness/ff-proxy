package repository

import (
	"context"
	"testing"

	"github.com/harness/ff-proxy/v2/cache"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/assert"
)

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
