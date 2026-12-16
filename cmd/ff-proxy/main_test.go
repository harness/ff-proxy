package main

import (
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHashCacheLimitFlagsRegistered(t *testing.T) {
	for _, name := range []string{hashCacheMaxEntriesFlag, hashCacheMaxBytesFlag} {
		registered := flag.Lookup(name)
		require.NotNil(t, registered, name)
		require.Equal(t, "0", registered.DefValue, name)
	}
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
