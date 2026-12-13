package client

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/miekg/dns"
)

func TestDialDNSRetriesOnlyLocalUDPBufferPressure(t *testing.T) {
	transient := &net.OpError{Op: "dial", Net: "udp", Err: noSocketBuffers}
	for _, tc := range []struct {
		name, network       string
		first, second, want error
		cancel              bool
		calls               int
	}{
		{"first dial succeeds", "udp", nil, nil, nil, false, 1},
		{"single UDP retry", "udp", transient, nil, nil, false, 2},
		{"bounded retry", "udp", transient, transient, transient, false, 2},
		{"honor cancellation", "udp", transient, nil, context.Canceled, true, 1},
		{"other error", "udp", net.ErrClosed, nil, net.ErrClosed, false, 1},
		{"no TCP retry", "tcp", transient, nil, transient, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			count := 0
			addr := "127.0.0.1:10053"
			_, err := dialDNS(ctx, tc.network, addr, func(c context.Context, peer string) (*dns.Conn, error) {
				if peer != addr || c != ctx {
					t.Fatal("changed DNS destination or deadline")
				}
				count++
				if tc.cancel {
					cancel()
				}
				if count == 1 {
					return nil, tc.first
				}
				return nil, tc.second
			})
			if !errors.Is(err, tc.want) || count != tc.calls {
				t.Fatalf("calls=%d error=%v", count, err)
			}
		})
	}
}
