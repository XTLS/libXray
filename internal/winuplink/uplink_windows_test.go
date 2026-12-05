package winuplink

import (
	"net/netip"
	"slices"
	"syscall"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

type testInterface struct {
	adapter *winipcfg.IPAdapterAddresses
	row     winipcfg.MibIfRow2
	route   winipcfg.MibIPforwardRow2
}

func newTestInterface(t *testing.T, id uint32, kind winipcfg.IfType, metric uint32, address string) testInterface {
	t.Helper()
	prefix := netip.MustParsePrefix(address)
	var storage syscall.RawSockaddrAny
	raw := (*winipcfg.RawSockaddrInet)(unsafe.Pointer(&storage))
	require.NoError(t, raw.SetAddr(prefix.Addr()))
	a := &winipcfg.IPAdapterAddresses{
		LUID: winipcfg.LUID(id), IfType: kind, OperStatus: winipcfg.IfOperStatusUp,
		Ipv4Metric: metric, Ipv6Metric: metric,
		FirstUnicastAddress: &windows.IpAdapterUnicastAddress{
			Address:  windows.SocketAddress{Sockaddr: &storage, SockaddrLength: int32(unsafe.Sizeof(*raw))},
			DadState: int32(winipcfg.DadStatePreferred), OnLinkPrefixLength: uint8(prefix.Bits()),
		},
	}
	if prefix.Addr().Is4() {
		a.IfIndex = id
	} else {
		a.IPv6IfIndex = id
	}
	row := winipcfg.MibIfRow2{
		InterfaceLUID: a.LUID, InterfaceGUID: windows.GUID{Data1: id}, Type: kind,
		InterfaceAndOperStatusFlags: winipcfg.IAOSFHardwareInterface,
	}
	route := winipcfg.MibIPforwardRow2{InterfaceLUID: a.LUID, ValidLifetime: 100}
	require.NoError(t, route.DestinationPrefix.SetPrefix(netip.PrefixFrom(prefix.Addr(), 0).Masked()))
	return testInterface{a, row, route}
}

func selectTestUplinks(hyperV map[windows.GUID]bool, interfaces ...testInterface) *Adapter {
	var adapters []*winipcfg.IPAdapterAddresses
	var rows []winipcfg.MibIfRow2
	var routes []winipcfg.MibIPforwardRow2
	for _, iface := range interfaces {
		adapters = append(adapters, iface.adapter)
		rows = append(rows, iface.row)
		routes = append(routes, iface.route)
	}
	return selectAdapter(adapters, routes, eligibleUplinks(rows, hyperV))
}

func TestSelectAdapterIgnoresVPNAndFollowsDefaultRoute(t *testing.T) {
	ethernet := newTestInterface(t, 10, winipcfg.IfTypeEthernetCSMACD, 20, "192.0.2.10/24")
	wifi := newTestInterface(t, 20, windows.IF_TYPE_IEEE80211, 30, "192.0.2.20/24")
	ppp := newTestInterface(t, 30, winipcfg.IfTypePPP, 1, "192.0.2.30/24")
	tap := newTestInterface(t, 40, winipcfg.IfTypeEthernetCSMACD, 1, "192.0.2.40/24")
	tap.row.InterfaceAndOperStatusFlags = 0 // Older TAP drivers report Ethernet but have no hardware.

	before := selectTestUplinks(nil, ppp, tap, wifi, ethernet)
	require.NotNil(t, before)
	require.EqualValues(t, 10, before.IPv4)
	ethernet.route.Metric = 15
	after := selectTestUplinks(nil, ppp, tap, wifi, ethernet)
	require.NotNil(t, after)
	require.EqualValues(t, 20, after.IPv4)
	require.NotEqual(t, before.Fingerprint, after.Fingerprint)
	wifi.adapter.OperStatus = winipcfg.IfOperStatusDown
	ethernet.adapter.OperStatus = winipcfg.IfOperStatusDown
	require.Nil(t, selectTestUplinks(nil, ppp, tap, wifi, ethernet))

	hostPort := newTestInterface(t, 50, winipcfg.IfTypeEthernetCSMACD, 30, "192.0.2.50/24")
	hostPort.row.InterfaceAndOperStatusFlags = 0
	ports := map[windows.GUID]bool{hostPort.row.InterfaceGUID: true}
	got := selectTestUplinks(ports, tap, hostPort)
	require.NotNil(t, got)
	require.EqualValues(t, 50, got.IPv4)
}

func TestSelectAdapterUsesDefaultRouteForEachFamily(t *testing.T) {
	v4 := newTestInterface(t, 10, winipcfg.IfTypeEthernetCSMACD, 100, "192.0.2.10/24")
	v6 := newTestInterface(t, 20, windows.IF_TYPE_IEEE80211, 5, "2001:db8:1::2/64")
	backup := newTestInterface(t, 30, winipcfg.IfTypeEthernetCSMACD, 5, "2001:db8:2::2/64")
	// An IPv6 address on the IPv4 winner is not evidence of an IPv6 default route.
	v4.adapter.IPv6IfIndex = v4.adapter.IfIndex
	v4.adapter.FirstUnicastAddress.Next = backup.adapter.FirstUnicastAddress

	v4Only := selectTestUplinks(nil, v4)
	require.NotNil(t, v4Only)
	require.Zero(t, v4Only.IPv6)
	v6Only := selectTestUplinks(nil, v6)
	require.NotNil(t, v6Only)
	require.Zero(t, v6Only.IPv4)
	require.EqualValues(t, 20, v6Only.IPv6)

	routes := []testInterface{backup, v6, v4}
	both := selectTestUplinks(nil, routes...)
	require.NotNil(t, both)
	require.EqualValues(t, 10, both.IPv4)
	require.EqualValues(t, 20, both.IPv6)
	require.NotEqual(t, v4Only.Fingerprint, both.Fingerprint)
	slices.Reverse(routes)
	require.Equal(t, both, selectTestUplinks(nil, routes...))

	v6.route.Metric = 1
	changed := selectTestUplinks(nil, v4, v6, backup)
	require.NotNil(t, changed)
	require.Equal(t, both.IPv4, changed.IPv4)
	require.EqualValues(t, 30, changed.IPv6)
	require.NotEqual(t, both.Fingerprint, changed.Fingerprint)
}
