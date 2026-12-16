package cache

import (
	"context"
	"errors"
	"testing"

	"github.com/harness/ff-proxy/v2/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyValCache_Set(t *testing.T) {
	ctx := context.Background()
	k := setupTestKeyValCache()

	testCases := []struct {
		name  string
		key   string
		value string
	}{
		{
			name:  "Set a valid key-value pair",
			key:   "testKey",
			value: "testValue",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := k.Set(ctx, tc.key, tc.value)
			require.NoError(t, err)
		})
	}
}

func TestKeyValCache_SetSerialized(t *testing.T) {
	ctx := context.Background()
	k := setupTestKeyValCache()

	require.NoError(t, k.SetSerialized(ctx, "validJSON", []byte(`"testValue"`)))
	var got string
	require.NoError(t, k.Get(ctx, "validJSON", &got))
	require.Equal(t, "testValue", got)

	require.ErrorContains(t, k.SetSerialized(ctx, "invalidJSON", []byte("not-json")), "invalid JSON")
	require.Error(t, k.Get(ctx, "invalidJSON", &got), "invalid data must not be stored")
}

func TestKeyValCache_Get(t *testing.T) {
	ctx := context.Background()
	k := setupTestKeyValCache()

	key := "testKey"
	value := "testValue"

	_ = k.Set(ctx, key, value)

	testCases := []struct {
		name      string
		key       string
		wantValue string
		wantErr   error
	}{
		{
			name:      "Get an existing key",
			key:       key,
			wantValue: value,
			wantErr:   nil,
		},
		{
			name:      "Get a non-existing key",
			key:       "nonexistentKey",
			wantValue: "",
			wantErr:   domain.ErrCacheNotFound,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var result string
			err := k.Get(ctx, tc.key, &result)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.True(t, errors.Is(err, tc.wantErr))
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.wantValue, result)
			}
		})
	}
}

func TestKeyValCache_GetSerialized(t *testing.T) {
	ctx := context.Background()
	k := setupTestKeyValCache()
	require.NoError(t, k.Set(ctx, "testKey", "testValue"))

	var got string
	serialized, err := k.GetSerialized(ctx, "testKey", &got)
	require.NoError(t, err)
	assert.Equal(t, "testValue", got)
	assert.JSONEq(t, `"testValue"`, string(serialized))

	_, err = k.GetSerialized(ctx, "nonexistentKey", &got)
	require.ErrorIs(t, err, domain.ErrCacheNotFound)
}

func TestKeyValCache_GetSerializedErrors(t *testing.T) {
	ctx := context.Background()
	k, server := newHashCacheTestBackend(t)
	require.NoError(t, k.Set(ctx, "testKey", "testValue"))

	k.unmarshalFn = func([]byte, interface{}) error { return errors.New("unmarshal failed") }
	_, err := k.GetSerialized(ctx, "testKey", new(string))
	require.ErrorContains(t, err, "unmarshal failed")

	server.SetError("unavailable")
	_, err = k.GetSerialized(ctx, "testKey", new(string))
	require.ErrorContains(t, err, "unavailable")
}

func TestKeyValCache_Delete(t *testing.T) {
	ctx := context.Background()
	k := setupTestKeyValCache()

	key := "testKey"
	value := "testValue"

	_ = k.Set(ctx, key, value)

	testCases := []struct {
		name    string
		key     string
		wantErr error
	}{
		{
			name:    "Delete an existing key",
			key:     key,
			wantErr: nil,
		},
		{
			name:    "Delete a non-existing key",
			key:     "nonexistentKey",
			wantErr: nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := k.Delete(ctx, tc.key)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.True(t, errors.Is(err, tc.wantErr))
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestKeyValCache_Keys(t *testing.T) {
	ctx := context.Background()
	k := setupTestKeyValCache()

	keys := []string{"key1", "key2", "key3"}

	for _, key := range keys {
		_ = k.Set(ctx, key, "value")
	}

	testCases := []struct {
		name     string
		pattern  string
		wantKeys []string
		wantErr  error
	}{
		{
			name:     "Get all keys",
			pattern:  "*",
			wantKeys: keys,
			wantErr:  nil,
		},
		{
			name:     "Get keys with a specific pattern",
			pattern:  "key[12]",
			wantKeys: []string{"key1", "key2"},
			wantErr:  nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := k.Keys(ctx, tc.pattern)

			if tc.wantErr != nil {
				require.Error(t, err)
				assert.True(t, errors.Is(err, tc.wantErr))
			} else {
				require.NoError(t, err)
				assert.ElementsMatch(t, tc.wantKeys, result)
			}
		})
	}
}
