package config

import "testing"

// A platform-injected PORT (Render) must take precedence over YIV_ADDR and be
// shaped into a listen address, so the first deploy binds the right port
// (decisions/0023).
func TestListenAddr(t *testing.T) {
	cases := []struct {
		name    string
		port    string
		yivAddr string
		want    string
	}{
		{"port bare number wins", "10000", ":8080", ":10000"},
		{"port already an addr", ":10000", "", ":10000"},
		{"no port falls back to YIV_ADDR", "", ":9090", ":9090"},
		{"no port, no YIV_ADDR -> default", "", "", ":8080"},
		{"port beats YIV_ADDR", "3000", ":9090", ":3000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PORT", tc.port)
			t.Setenv("YIV_ADDR", tc.yivAddr)
			if got := listenAddr(); got != tc.want {
				t.Fatalf("listenAddr() = %q, want %q", got, tc.want)
			}
		})
	}
}
