package db

import (
	"runtime"
	"testing"
)

func TestThePoolHasAtLeastTenConnectionsUnlessTheURLSaysOtherwise(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want int32
	}{
		{"postgres://lanes@localhost/lanes", max(int32(runtime.NumCPU()), 10)},
		{"postgres://lanes:pool_max_conns=1@localhost/lanes", max(int32(runtime.NumCPU()), 10)},
		{"postgres://lanes@localhost/lanes?sslmode=disable&pool_max_conns=3", 3},
		{"host=localhost user=lanes pool_max_conns=5", 5},
	} {
		config, err := poolConfig(tc.url)
		if err != nil {
			t.Fatalf("%s: %v", tc.url, err)
		}
		if config.MaxConns != tc.want {
			t.Errorf("%s: %d connections, want %d", tc.url, config.MaxConns, tc.want)
		}
	}
	if _, err := poolConfig("postgres://lanes@localhost/lanes?pool_max_conns=many"); err == nil {
		t.Error("a pool_max_conns that is no number was taken")
	}
}
