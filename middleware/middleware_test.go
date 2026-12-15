package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v4"
	"github.com/harness/ff-proxy/domain"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
)

func newMiddlewareTestContext(method, path, route string) (echo.Context, *httptest.ResponseRecorder) {
	e := echo.New()
	req := httptest.NewRequest(method, path, nil)
	recorder := httptest.NewRecorder()
	c := e.NewContext(req, recorder)
	c.SetPath(route)
	return c, recorder
}

func TestClaimsFromContext(t *testing.T) {
	c, _ := newMiddlewareTestContext(http.MethodGet, "/stream", "/stream")
	if _, ok := ClaimsFromContext(c); ok {
		t.Fatal("expected no claims before authentication")
	}

	expected := &domain.Claims{Environment: "env-a"}
	c.Set(tokenClaims.String(), expected)
	actual, ok := ClaimsFromContext(c)
	if !ok {
		t.Fatal("expected claims after authentication")
	}
	assert.Equal(t, expected, actual)
}

func TestSkipValidateEnv(t *testing.T) {
	testCases := []struct {
		name       string
		method     string
		path       string
		bypassAuth bool
		expected   bool
	}{
		{name: "auth", method: http.MethodPost, path: "/client/auth", expected: true},
		{name: "stream", method: http.MethodGet, path: "/stream", expected: true},
		{name: "health", method: http.MethodGet, path: "/health", expected: true},
		{name: "prometheus", method: http.MethodGet, path: "/metrics", expected: true},
		{name: "metrics post", method: http.MethodPost, path: "/metrics", expected: false},
		{name: "client route", method: http.MethodGet, path: "/client/env/env-a/feature-configs", expected: false},
		{name: "bypass auth", method: http.MethodGet, path: "/client/env/env-a/feature-configs", bypassAuth: true, expected: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newMiddlewareTestContext(tc.method, tc.path, tc.path)
			assert.Equal(t, tc.expected, skipValidateEnv(c, tc.bypassAuth))
		})
	}
}

func TestValidateEnvironment(t *testing.T) {
	testCases := []struct {
		name           string
		claims         *domain.Claims
		requestedEnv   string
		bypassAuth     bool
		expectedCalled bool
		expectedError  string
		expectedStatus int
	}{
		{
			name:           "matching environment",
			claims:         &domain.Claims{Environment: "env-a"},
			requestedEnv:   "env-a",
			expectedCalled: true,
		},
		{
			name:           "mismatched environment",
			claims:         &domain.Claims{Environment: "env-a"},
			requestedEnv:   "env-b",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:          "missing claims",
			requestedEnv:  "env-a",
			expectedError: "missing token claims",
		},
		{
			name:           "bypass auth",
			requestedEnv:   "env-b",
			bypassAuth:     true,
			expectedCalled: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newMiddlewareTestContext(http.MethodGet, "/client/env/"+tc.requestedEnv+"/feature-configs", "/client/env/:environment_uuid/feature-configs")
			c.SetParamNames("environment_uuid")
			c.SetParamValues(tc.requestedEnv)
			if tc.claims != nil {
				c.Set(tokenClaims.String(), tc.claims)
			}

			called := false
			handler := ValidateEnvironment(tc.bypassAuth)(func(c echo.Context) error {
				called = true
				return nil
			})
			err := handler(c)

			assert.Equal(t, tc.expectedCalled, called)
			if tc.expectedError != "" {
				assert.EqualError(t, err, tc.expectedError)
			} else if tc.expectedStatus != 0 {
				httpError, ok := err.(*echo.HTTPError)
				if !ok {
					t.Fatalf("expected an Echo HTTP error, got %v", err)
				}
				assert.Equal(t, tc.expectedStatus, httpError.Code)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestNewEchoAuthMiddlewareValidatesKeyType(t *testing.T) {
	const (
		configRoute = "/client/env/:environment_uuid/feature-configs"
		evalRoute   = "/client/env/:environment_uuid/target/:target/evaluations"
	)

	testCases := []struct {
		name           string
		route          string
		keyType        domain.APIKeyType
		expectedStatus int
		expectedClaims bool
	}{
		{name: "server key can read config", route: configRoute, keyType: domain.APIKeyTypeServer, expectedStatus: http.StatusOK, expectedClaims: true},
		{name: "client key cannot read config", route: configRoute, keyType: domain.APIKeyTypeClient, expectedStatus: http.StatusUnauthorized},
		{name: "legacy key cannot read config", route: configRoute, expectedStatus: http.StatusUnauthorized},
		{name: "client key can evaluate", route: evalRoute, keyType: domain.APIKeyTypeClient, expectedStatus: http.StatusOK, expectedClaims: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			authToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &domain.Claims{
				Environment: "env-a",
				KeyType:     tc.keyType,
			}).SignedString([]byte("secret"))
			if err != nil {
				t.Fatal(err)
			}

			c, recorder := newMiddlewareTestContext(http.MethodGet, "/client/env/env-a", tc.route)
			c.Request().Header.Set("Authorization", "Bearer "+authToken)
			handler := NewEchoAuthMiddleware([]byte("secret"), false)(func(c echo.Context) error {
				return c.NoContent(http.StatusOK)
			})
			_ = handler(c)

			assert.Equal(t, tc.expectedStatus, recorder.Code)
			_, ok := ClaimsFromContext(c)
			assert.Equal(t, tc.expectedClaims, ok)
		})
	}
}
