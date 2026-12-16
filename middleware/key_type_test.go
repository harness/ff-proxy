package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v4"
	"github.com/harness/ff-proxy/v2/domain"
	"github.com/labstack/echo/v4"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewEchoAuthMiddlewareKeyTypeLookupError(t *testing.T) {
	currentSecret := []byte("current-secret")
	legacySecret := []byte("legacy-secret")

	for _, tc := range []struct {
		name          string
		signingSecret []byte
	}{
		{name: "current secret", signingSecret: currentSecret},
		{name: "legacy secret", signingSecret: legacySecret},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := &domain.Claims{APIKey: "hashed-key", Environment: "env"}
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(tc.signingSecret)
			require.NoError(t, err)

			e := echo.New()
			req := httptest.NewRequest(http.MethodGet, "/client/env/env/feature-configs", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)
			c.SetPath(domain.FeatureConfigsRoute)
			repo := &mockKeyLookup{shouldExist: true, keyTypeErr: errors.New("cache failure")}
			handler := NewEchoAuthMiddleware(nil, repo, currentSecret, [][]byte{legacySecret}, false, prometheus.NewRegistry())(func(c echo.Context) error {
				return c.NoContent(http.StatusOK)
			})
			_ = handler(c)

			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			_, ok := c.Get(tokenClaims.String()).(*domain.Claims)
			assert.False(t, ok)
		})
	}
}

func TestNewEchoAuthMiddlewareResolvesPreUpgradeTokenType(t *testing.T) {
	secret := []byte("current-secret")
	claims := &domain.Claims{APIKey: "auth-key-hash", Environment: "env"}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret)
	require.NoError(t, err)

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/client/env/env/feature-configs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetPath(domain.FeatureConfigsRoute)
	handler := NewEchoAuthMiddleware(nil, &mockKeyLookup{shouldExist: true, keyType: domain.APIKeyTypeServer}, secret, nil, false, prometheus.NewRegistry())(func(c echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	_ = handler(c)

	assert.Equal(t, http.StatusOK, rec.Code)
	resolvedClaims, ok := c.Get(tokenClaims.String()).(*domain.Claims)
	assert.True(t, ok)
	assert.Equal(t, domain.APIKeyTypeServer, resolvedClaims.KeyType)
}

func TestNewEchoAuthMiddlewareEnforcesKeyType(t *testing.T) {
	currentSecret := []byte("current-secret")
	legacySecret := []byte("legacy-secret")
	routes := []struct {
		name       string
		path       string
		requestURL string
	}{
		{name: "feature configs", path: domain.FeatureConfigsRoute, requestURL: "/client/env/env/feature-configs"},
		{name: "feature config", path: domain.FeatureConfigsIdentifierRoute, requestURL: "/client/env/env/feature-configs/flag"},
		{name: "segments", path: domain.SegmentsRoute, requestURL: "/client/env/env/target-segments"},
		{name: "segment", path: domain.SegmentsIdentifierRoute, requestURL: "/client/env/env/target-segments/group"},
		{name: "evaluations", path: domain.EvaluationsRoute, requestURL: "/client/env/env/target/target/evaluations"},
	}
	keyTypes := []struct {
		name    string
		keyType domain.APIKeyType
	}{
		{name: "server", keyType: domain.APIKeyTypeServer},
		{name: "client", keyType: domain.APIKeyTypeClient},
		{name: "legacy untyped", keyType: ""},
	}

	for _, route := range routes {
		for _, kt := range keyTypes {
			for _, secret := range []struct {
				name   string
				secret []byte
			}{{name: "current secret", secret: currentSecret}, {name: "legacy secret", secret: legacySecret}} {
				t.Run(route.name+"/"+kt.name+"/"+secret.name, func(t *testing.T) {
					claims := &domain.Claims{APIKey: "hash", Environment: "env", KeyType: kt.keyType}
					token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(secret.secret)
					require.NoError(t, err)

					e := echo.New()
					req := httptest.NewRequest(http.MethodGet, route.requestURL, nil)
					req.Header.Set("Authorization", "Bearer "+token)
					rec := httptest.NewRecorder()
					c := e.NewContext(req, rec)
					c.SetPath(route.path)
					handler := NewEchoAuthMiddleware(nil, &mockKeyLookup{shouldExist: true}, currentSecret, [][]byte{legacySecret}, false, prometheus.NewRegistry())(func(c echo.Context) error {
						return c.NoContent(http.StatusOK)
					})
					_ = handler(c)

					want := http.StatusOK
					if route.path != domain.EvaluationsRoute && kt.keyType != domain.APIKeyTypeServer {
						want = http.StatusUnauthorized
					}
					assert.Equal(t, want, rec.Code)
				})
			}
		}
	}
}
