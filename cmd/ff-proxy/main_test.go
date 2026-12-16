package main

import (
	"flag"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHashCacheDurations(t *testing.T) {
	testCases := []struct {
		name        string
		ttlMinutes  int
		wantTTL     time.Duration
		wantCleanup time.Duration
	}{
		{name: "default", ttlMinutes: 1, wantTTL: time.Minute, wantCleanup: 2 * time.Minute},
		{name: "custom", ttlMinutes: 5, wantTTL: 5 * time.Minute, wantCleanup: 6 * time.Minute},
		{name: "zero uses default", ttlMinutes: 0, wantTTL: time.Minute, wantCleanup: 2 * time.Minute},
		{name: "negative uses default", ttlMinutes: -1, wantTTL: time.Minute, wantCleanup: 2 * time.Minute},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ttl, cleanup := hashCacheDurations(tc.ttlMinutes)
			require.Equal(t, tc.wantTTL, ttl)
			require.Equal(t, tc.wantCleanup, cleanup)
		})
	}
}

func TestHashCacheLimitFlagsRegistered(t *testing.T) {
	for _, name := range []string{hashCacheMaxEntriesFlag, hashCacheMaxBytesFlag} {
		registered := flag.Lookup(name)
		require.NotNil(t, registered, name)
		require.Equal(t, "0", registered.DefValue, name)
	}
}

func TestHashCacheTTLFlagRegistered(t *testing.T) {
	registered := flag.Lookup(hashCacheTTLMinutesFlag)
	require.NotNil(t, registered)
	require.Equal(t, "1", registered.DefValue)
}

func TestLoadFlagsFromEnv(t *testing.T) {
	t.Setenv("FF_PROXY_TEST_LIMIT", "17")
	t.Setenv("FF_PROXY_TEST_MISSING", "")
	originalArgs := os.Args
	t.Cleanup(func() { os.Args = originalArgs })
	os.Args = []string{"ff-proxy.test"}

	loadFlagsFromEnv(map[string]string{
		"FF_PROXY_TEST_LIMIT":   "hash-cache-max-entries",
		"FF_PROXY_TEST_MISSING": "hash-cache-max-bytes",
	})
	require.Equal(t, []string{"ff-proxy.test", "--hash-cache-max-entries=17"}, os.Args)
}
