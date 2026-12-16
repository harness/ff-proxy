package domain

import (
	"encoding/json"
	"testing"

	clientgen "github.com/harness/ff-proxy/v2/gen/client"
	"github.com/stretchr/testify/assert"
	"gopkg.in/yaml.v2"
)

func TestAuthKeyDecoding(t *testing.T) {
	testCases := []struct {
		name      string
		jsonInput string
		yamlInput string
		expected  AuthKey
	}{
		{name: "legacy string", jsonInput: `"hash"`, yamlInput: `hash`, expected: AuthKey{Key: "hash"}},
		{name: "server normalizes case", jsonInput: `{"key":"hash","type":"SERVER"}`, yamlInput: "key: hash\ntype: SERVER", expected: AuthKey{Key: "hash", Type: APIKeyTypeServer}},
		{name: "client", jsonInput: `{"key":"hash","type":"client"}`, yamlInput: "key: hash\ntype: client", expected: AuthKey{Key: "hash", Type: APIKeyTypeClient}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var fromJSON AuthKey
			assert.NoError(t, json.Unmarshal([]byte(tc.jsonInput), &fromJSON))
			assert.Equal(t, tc.expected, fromJSON)

			var fromYAML AuthKey
			assert.NoError(t, yaml.Unmarshal([]byte(tc.yamlInput), &fromYAML))
			assert.Equal(t, tc.expected, fromYAML)
		})
	}
}

func TestToProxyConfigMapsAPIKeyDetails(t *testing.T) {
	var generated clientgen.ProxyConfig
	assert.NoError(t, json.Unmarshal([]byte(`{"environments":[{"apiKeys":["hash"],"apiKeyDetails":[{"key":"hash","type":"SERVER"}],"featureConfigs":[],"segments":[]}]}`), &generated))

	config := ToProxyConfig(generated)
	if assert.Len(t, config.Environments, 1) {
		assert.Equal(t, []string{"hash"}, config.Environments[0].APIKeys)
		assert.Equal(t, []AuthKey{{Key: "hash", Type: APIKeyTypeServer}}, config.Environments[0].APIKeyDetails)
	}
}

func TestNewAuthTypeKey(t *testing.T) {
	assert.Equal(t, "auth-type-auth-key-hash", NewAuthTypeKey(NewAuthAPIKey("hash")))
}

func TestEffectiveAPIKeys(t *testing.T) {
	legacy := Environments{APIKeys: []string{"legacy"}}
	assert.Equal(t, []AuthKey{{Key: "legacy"}}, legacy.EffectiveAPIKeys())

	typed := Environments{APIKeys: []string{"legacy"}, APIKeyDetails: []AuthKey{{Key: "typed", Type: APIKeyTypeServer}}}
	assert.Equal(t, typed.APIKeyDetails, typed.EffectiveAPIKeys())
}

func TestAuthKeyRejectsInvalidJSON(t *testing.T) {
	var key AuthKey
	assert.Error(t, json.Unmarshal([]byte(`123`), &key))
}

func TestAuthKeyRejectsInvalidYAML(t *testing.T) {
	var key AuthKey
	assert.Error(t, yaml.Unmarshal([]byte(`- item`), &key))
}

func TestNewAuthTypeKey(t *testing.T) {
	assert.Equal(t, "auth-type-auth-key-hash", NewAuthTypeKey(NewAuthAPIKey("hash")))
}
