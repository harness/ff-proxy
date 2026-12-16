package domain

import (
	"fmt"
	"strings"

	jsoniter "github.com/json-iterator/go"
)

// APIKeyType identifies whether an SDK key belongs to a client or server SDK.
type APIKeyType string

// SDK key types used in authentication claims and offline configuration.
const (
	APIKeyTypeClient APIKeyType = "client"
	APIKeyTypeServer APIKeyType = "server"
)

// AuthKey is an API key hash and its SDK type in proxy configuration.
type AuthKey struct {
	Key  AuthAPIKey `json:"key"  yaml:"key"`
	Type APIKeyType `json:"type" yaml:"type"`
}

// NewAuthKey creates a typed API key with normalized type casing.
func NewAuthKey(key AuthAPIKey, keyType APIKeyType) AuthKey {
	return AuthKey{Key: key, Type: APIKeyType(strings.ToLower(string(keyType)))}
}

// UnmarshalJSON accepts both the legacy string format and the typed object format.
func (a *AuthKey) UnmarshalJSON(data []byte) error {
	var key AuthAPIKey
	if err := jsoniter.Unmarshal(data, &key); err == nil {
		a.Key = key
		a.Type = ""
		return nil
	}

	type authKey AuthKey
	var parsed authKey
	if err := jsoniter.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*a = NewAuthKey(parsed.Key, parsed.Type)
	return nil
}

// UnmarshalYAML accepts both the legacy string format and the typed object format.
func (a *AuthKey) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var key AuthAPIKey
	if err := unmarshal(&key); err == nil {
		a.Key = key
		a.Type = ""
		return nil
	}

	type authKey AuthKey
	var parsed authKey
	if err := unmarshal(&parsed); err != nil {
		return err
	}
	*a = NewAuthKey(parsed.Key, parsed.Type)
	return nil
}

// NewAuthTypeKey returns the cache key used for an API key's SDK type.
func NewAuthTypeKey(key AuthAPIKey) string {
	return fmt.Sprintf("auth-type-%s", key)
}
