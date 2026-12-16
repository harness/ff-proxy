package cache

import (
	"context"
	"testing"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/log"
	"github.com/stretchr/testify/assert"
)

func TestRefresherAddsTypedAPIKey(t *testing.T) {
	var added []domain.AuthConfig
	authRepo := mockAuthRepo{
		addFn: func(ctx context.Context, values ...domain.AuthConfig) error {
			added = append(added, values...)
			return nil
		},
		patchAPIConfigForEnvironmentFn: func(ctx context.Context, envID, apikey, action string) error {
			return nil
		},
	}
	var inventory map[string]int64
	inventoryRepo := mockInventoryRepo{
		patchFn: func(ctx context.Context, key string, patch func(map[string]int64) (map[string]int64, error)) error {
			var err error
			inventory, err = patch(map[string]int64{})
			return err
		},
	}
	refresher := Refresher{log: log.NewNoOpLogger(), config: mockConfig{}, inventory: inventoryRepo, authRepo: authRepo}

	assert.NoError(t, refresher.handleAddAPIKeyEvent(context.Background(), "env", "hash", "SERVER"))
	assert.Equal(t, []domain.AuthConfig{{APIKey: "auth-key-hash", EnvironmentID: "env", KeyType: domain.APIKeyTypeServer}}, added)
	assert.Contains(t, inventory, "auth-key-hash")
	assert.NotContains(t, inventory, "auth-type-auth-key-hash")
}
