package token

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/harness/ff-proxy/domain"
	"github.com/harness/ff-proxy/log"
)

type authRepo interface {
	Get(context context.Context, key domain.AuthAPIKey) (string, error)
	GetKeyType(context context.Context, key domain.AuthAPIKey) (domain.APIKeyType, error)
}

type hasher interface {
	Hash(s string) string
}

// TokenSource is a type that can create and validate tokens
type TokenSource struct {
	repo   authRepo
	hasher hasher
	secret []byte
	log    log.Logger
}

// NewTokenSource creates a new TokenSource
func NewTokenSource(l log.Logger, repo authRepo, hasher hasher, secret []byte) TokenSource {
	l = l.With("component", "TokenSource")
	return TokenSource{log: l, repo: repo, hasher: hasher, secret: secret}
}

// GenerateToken creates a token from a key
func (a TokenSource) GenerateToken(key string) (domain.Token, error) {
	h := a.hasher.Hash(key)

	k := domain.NewAuthAPIKey(h)

	env, err := a.repo.Get(context.Background(), k)
	if err != nil {
		return domain.Token{}, fmt.Errorf("%w: key not found", err)
	}

	keyType, err := a.repo.GetKeyType(context.Background(), k)
	if err != nil && !errors.Is(err, domain.ErrCacheNotFound) {
		return domain.Token{}, fmt.Errorf("failed to get key type: %w", err)
	}

	t := time.Now().Unix()
	c := domain.Claims{
		Environment:       env,
		ClusterIdentifier: "1",
		KeyType:           keyType,
		StandardClaims: jwt.StandardClaims{
			IssuedAt:  t,
			NotBefore: t,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	authToken, err := token.SignedString(a.secret)
	if err != nil {
		return domain.Token{}, err
	}

	return domain.NewToken(authToken, c), nil
}
