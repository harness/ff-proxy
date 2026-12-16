package token

import (
	"context"
	"errors"
	"testing"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/harness/ff-proxy/v2/hash"
	"github.com/harness/ff-proxy/v2/log"
	"github.com/stretchr/testify/assert"
)

type keyTypeAuthRepo struct {
	keyType domain.APIKeyType
	err     error
}

func (k keyTypeAuthRepo) Get(context.Context, domain.AuthAPIKey) (string, bool, error) {
	return "env", true, nil
}

func (k keyTypeAuthRepo) GetKeyType(context.Context, domain.AuthAPIKey) (domain.APIKeyType, error) {
	return k.keyType, k.err
}

func TestGenerateTokenKeyTypeLookup(t *testing.T) {
	source := NewSource(log.NewNoOpLogger(), keyTypeAuthRepo{err: errors.New("cache failed")}, hash.NewSha256(), []byte("secret"))
	_, err := source.GenerateToken("key")
	assert.ErrorContains(t, err, "cache failed")

	legacySource := NewSource(log.NewNoOpLogger(), keyTypeAuthRepo{err: domain.ErrCacheNotFound}, hash.NewSha256(), []byte("secret"))
	token, err := legacySource.GenerateToken("key")
	assert.NoError(t, err)
	assert.Equal(t, domain.APIKeyType(""), token.Claims().KeyType)
}
