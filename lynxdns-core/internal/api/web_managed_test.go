package api

import "testing"

func TestManagementIPv4UsesOnlyAnActivePrivateAddress(t *testing.T) {
	for _, tc := range []struct{ label, data, want string }{
		{"up", `{"up":true,"ipv4-address":[{"address":"203.0.113.10"},{"address":"10.0.0.42"}]}`, "10.0.0.42"},
		{"down", `{"up":false,"ipv4-address":[{"address":"10.0.0.42"}]}`, ""},
		{"absent", `{"up":true}`, ""},
		{"no eligible addresses", `{"up":true,"ipv4-address":[{"address":"8.8.8.8"},{"address":"127.0.0.1"},{"address":"169.254.8.8"},{"address":"fd00::1"}]}`, ""},
		{"invalid", `not a netifd response`, ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if got := managementIPv4([]byte(tc.data)); got != tc.want {
				t.Fatalf("got %q; want %q", got, tc.want)
			}
		})
	}
}
