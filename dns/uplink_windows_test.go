package dns

import (
	"net"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xtls/libxray/internal/winuplink"
	"github.com/xtls/xray-core/transport/internet"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

func TestSetDNSOwnsOnlyItsWindowsController(t *testing.T) {
	saved := internet.Controllers
	internet.Controllers = nil
	t.Cleanup(func() {
		ResetDNS()
		internet.Controllers = saved
	})
	var called []string
	register := func(name string) {
		require.NoError(t, internet.RegisterDialerController(func(string, string, syscall.RawConn) error {
			called = append(called, name)
			return nil
		}))
	}
	register("before")
	require.NoError(t, SetDNS("127.0.0.1:53"))
	register("after")
	require.NoError(t, SetDNS("[::1]:53"))
	require.Len(t, internet.Controllers, 3)
	active := net.DefaultResolver
	require.Error(t, SetDNS("invalid:53"))
	require.Same(t, active, net.DefaultResolver)
	ResetDNS()
	ResetDNS()
	require.Len(t, internet.Controllers, 2)
	for _, control := range internet.Controllers {
		require.NoError(t, control("udp4", "127.0.0.1:53", nil))
	}
	require.Equal(t, []string{"before", "after"}, called)
	require.NoError(t, SetDNS("127.0.0.1:53"))
	require.Len(t, internet.Controllers, 3)
}

func TestSetDNSRollsBackFailedWindowsRegistration(t *testing.T) {
	before, count := net.DefaultResolver, len(internet.Controllers)
	internet.UseAlternativeSystemDialer(internet.WithAdapter(nil))
	t.Cleanup(func() { internet.UseAlternativeSystemDialer(nil); ResetDNS() })
	require.Error(t, SetDNS("127.0.0.1:53"))
	require.Same(t, before, net.DefaultResolver)
	require.Len(t, internet.Controllers, count)
	internet.UseAlternativeSystemDialer(nil)
	require.NoError(t, SetDNS("127.0.0.1:53"))
	require.Len(t, internet.Controllers, count+1)
}

func loopbackUplink(t *testing.T) winuplink.Adapter {
	t.Helper()
	adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, 0)
	require.NoError(t, err)
	for _, a := range adapters {
		if a.IfType == winipcfg.IfTypeSoftwareLoopback {
			require.NotZero(t, a.IfIndex)
			require.NotZero(t, a.IPv6IfIndex)
			return winuplink.Adapter{IPv4: a.IfIndex, IPv6: a.IPv6IfIndex}
		}
	}
	t.Fatal("Windows loopback interface missing")
	return winuplink.Adapter{}
}

func TestIPv6OnlyUplinkRestrictsDualStackUDP(t *testing.T) {
	loopback := loopbackUplink(t).IPv6
	fd, err := windows.Socket(windows.AF_INET6, windows.SOCK_DGRAM, 0)
	require.NoError(t, err)
	t.Cleanup(func() { windows.Closesocket(fd) })
	require.NoError(t, windows.SetsockoptInt(fd, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, 0))
	require.NoError(t, bindUplink(fd, "udp6", &winuplink.Adapter{IPv6: loopback}))
	index, err := windows.GetsockoptInt(fd, windows.IPPROTO_IPV6, unicastInterface)
	require.NoError(t, err)
	require.EqualValues(t, loopback, index)
	only, err := windows.GetsockoptInt(fd, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY)
	require.NoError(t, err)
	require.NotZero(t, only)
}

func TestWindowsUplinkBindsSocketsWithoutSendingTraffic(t *testing.T) {
	adapter, err := winuplink.Current()
	if err != nil {
		t.Fatal(err)
	}
	if adapter == nil {
		adapter = &winuplink.Adapter{}
	}
	// Exercise Winsock for both families even on a single-stack host. When
	// only one family has a default route, the two indices belong to distinct NICs.
	loopback := loopbackUplink(t)
	if adapter.IPv4 == 0 {
		adapter.IPv4 = loopback.IPv4
	}
	if adapter.IPv6 == 0 {
		adapter.IPv6 = loopback.IPv6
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
