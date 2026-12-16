package local

import (
	"context"
	"testing"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/assert"
)

func TestConfigPopulatePreservesOfflineKeyType(t *testing.T) {
	config := Config{config: map[string]configObject{
		"env-env": {
			Environment: "env",
			Auth:        []domain.AuthKey{{Key: "hash", Type: domain.APIKeyTypeServer}},
		},
	}}
	authRepo := &mockAuthRepo{add: func(ctx context.Context, config ...domain.AuthConfig) error { return nil }}
	flagRepo := &mockFlagRepo{add: func(ctx context.Context, config ...domain.FlagConfig) error { return nil }}
	segmentRepo := &mockSegmentRepo{add: func(ctx context.Context, config ...domain.SegmentConfig) error { return nil }}

	assert.NoError(t, config.Populate(context.Background(), authRepo, flagRepo, segmentRepo))
	assert.Equal(t, []domain.AuthConfig{{APIKey: "auth-key-hash", EnvironmentID: "env", KeyType: domain.APIKeyTypeServer}}, authRepo.config)
}
