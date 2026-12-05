//go:build windows || (linux && !android)

package dns

import (
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	xrayNet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
)

func TestSetDNSInstallsAndRestoresResolver(t *testing.T) {
	original := net.DefaultResolver
	originalXray := xrayNet.DefaultResolver
	t.Cleanup(ResetDNS)

	require.NoError(t, SetDNS("127.0.0.1:53"))
	require.NotSame(t, original, net.DefaultResolver)
	require.Same(t, net.DefaultResolver, xrayNet.DefaultResolver)
	require.True(t, net.DefaultResolver.PreferGo)

	ResetDNS()
	require.Same(t, original, net.DefaultResolver)
	require.Same(t, originalXray, xrayNet.DefaultResolver)
}

func TestSetDNSRejectsInvalidServerBeforeInstallingResolver(t *testing.T) {
	original := net.DefaultResolver
	originalXray := xrayNet.DefaultResolver
	require.Error(t, SetDNS("example.com:53"))
	require.Same(t, original, net.DefaultResolver)
	require.Same(t, originalXray, xrayNet.DefaultResolver)
}

func TestAutoDNSUsesCurrentControllerForEverySocket(t *testing.T) {
	saved := internet.Controllers
	internet.Controllers = nil
	t.Cleanup(func() { internet.Controllers = saved })
	resolver, err := newDesktopResolver("192.0.2.12:53")
	require.NoError(t, err)
	dial := func() error {
		conn, err := resolver.Dial(t.Context(), "udp", "127.0.0.1:53")
		if conn != nil {
			conn.Close()
		}
		return err
	}
	require.ErrorContains(t, dial(), "uplink controller is unavailable")
	for _, failure := range []string{"wired", "wireless"} {
		reason := errors.New(failure)
		internet.Controllers = []func(string, string, syscall.RawConn) error{
			func(network, address string, _ syscall.RawConn) error {
				require.Equal(t, "udp4", network)
				require.Equal(t, "192.0.2.12:53", address)
				return reason
			},
		}
		require.ErrorIs(t, dial(), reason)
	}
}
