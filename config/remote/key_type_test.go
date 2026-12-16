package remote

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/assert"
)

func TestConfigPopulateUsesTypedAPIKeyDetails(t *testing.T) {
	envID := uuid.MustParse("2fd10ce3-7ed6-466f-a768-e4df08f566b0")
	config := Config{proxyConfig: []domain.ProxyConfig{{Environments: []domain.Environments{{
		ID:      envID,
		APIKeys: []string{"legacy-placeholder"},
		APIKeyDetails: []domain.AuthKey{
			{Key: "server-hash", Type: domain.APIKeyTypeServer},
			{Key: "client-hash", Type: domain.APIKeyTypeClient},
		},
	}}}}}
	authRepo := &mockAuthRepo{
		add: func(ctx context.Context, config ...domain.AuthConfig) error { return nil },
		addAPIConfigsForEnvironmentFn: func(ctx context.Context, envID string, apiKeys []string) error {
			assert.Equal(t, []string{"auth-key-server-hash", "auth-key-client-hash"}, apiKeys)
			return nil
		},
	}

	assert.NoError(t, config.Populate(context.Background(), authRepo, &mockFlagRepo{}, &mockSegmentRepo{}))
	assert.Equal(t, []domain.AuthConfig{
		{APIKey: "auth-key-server-hash", EnvironmentID: domain.EnvironmentID(envID.String()), KeyType: domain.APIKeyTypeServer},
		{APIKey: "auth-key-client-hash", EnvironmentID: domain.EnvironmentID(envID.String()), KeyType: domain.APIKeyTypeClient},
	}, authRepo.config)
}
