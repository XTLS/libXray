package main

import (
	"testing"

	"github.com/xtls/libxray/internal/winuplink"
	"golang.org/x/sys/windows"
)

func TestWindowsUplinkBindsSocketsWithoutSendingTraffic(t *testing.T) {
	adapter, err := winuplink.Current()
	if err != nil {
		t.Fatal(err)
	}
	if adapter == nil {
		t.Skip("no physical default route")
	}
	for _, tc := range []struct {
		name                string
		family, kind, proto int
		index               uint32
	}{
		{"tcp4", windows.AF_INET, windows.SOCK_STREAM, windows.IPPROTO_IP, adapter.IPv4},
		{"udp4", windows.AF_INET, windows.SOCK_DGRAM, windows.IPPROTO_IP, adapter.IPv4},
		{"tcp6", windows.AF_INET6, windows.SOCK_STREAM, windows.IPPROTO_IPV6, adapter.IPv6},
		{"udp6", windows.AF_INET6, windows.SOCK_DGRAM, windows.IPPROTO_IPV6, adapter.IPv6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.index == 0 {
				t.Skip("address family unavailable")
			}
			fd, err := windows.Socket(tc.family, tc.kind, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.Closesocket(fd)
			if tc.family == windows.AF_INET6 {
				if err := windows.SetsockoptInt(fd, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, 1); err != nil {
					t.Fatal(err)
				}
			}
			if err := bindUplink(fd, tc.name, adapter); err != nil {
				t.Fatal(err)
			}
			// Winsock reads the selected index in host order for both families.
			got, err := windows.GetsockoptInt(fd, tc.proto, unicastInterface)
			if err != nil || uint32(got) != tc.index {
				t.Fatalf("socket index = %d, want %d, err = %v", uint32(got), tc.index, err)
			}
		})
	}
	t.Run("dual-stack UDP", func(t *testing.T) {
		if adapter.IPv4 == 0 || adapter.IPv6 == 0 {
			t.Skip("both address families required")
		}
		fd, err := windows.Socket(windows.AF_INET6, windows.SOCK_DGRAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.Closesocket(fd)
		if err := windows.SetsockoptInt(fd, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, 0); err != nil {
			t.Fatal(err)
		}
		if err := bindUplink(fd, "udp6", adapter); err != nil {
			t.Fatal(err)
		}
		for level, index := range map[int]uint32{windows.IPPROTO_IP: adapter.IPv4, windows.IPPROTO_IPV6: adapter.IPv6} {
			got, err := windows.GetsockoptInt(fd, level, unicastInterface)
			if err != nil || uint32(got) != index {
				t.Fatalf("level %d: socket index = %d, want %d, err = %v", level, got, index, err)
			}
		}
	})
}
