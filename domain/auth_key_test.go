package domain

import (
	"encoding/json"
	"testing"
)

func TestAuthKeyUnmarshalJSON(t *testing.T) {
	testCases := []struct {
		name         string
		input        string
		expectedKey  AuthAPIKey
		expectedType APIKeyType
	}{
		{
			name:        "legacy string key",
			input:       `"hashed-key"`,
			expectedKey: "hashed-key",
		},
		{
			name:         "typed server key normalizes case",
			input:        `{"key":"hashed-key","type":"SERVER"}`,
			expectedKey:  "hashed-key",
			expectedType: APIKeyTypeServer,
		},
		{
			name:         "typed client key",
			input:        `{"key":"hashed-key","type":"client"}`,
			expectedKey:  "hashed-key",
			expectedType: APIKeyTypeClient,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var key AuthKey
			if err := json.Unmarshal([]byte(tc.input), &key); err != nil {
				t.Fatal(err)
			}
			if key.Key != tc.expectedKey {
				t.Fatalf("expected key %q, got %q", tc.expectedKey, key.Key)
			}
			if key.Type != tc.expectedType {
				t.Fatalf("expected type %q, got %q", tc.expectedType, key.Type)
			}
		})
	}
}

func TestAuthKeyUnmarshalJSONRejectsInvalidInput(t *testing.T) {
	var key AuthKey
	if err := json.Unmarshal([]byte(`123`), &key); err == nil {
		t.Fatal("expected invalid input to return an error")
	}
}
