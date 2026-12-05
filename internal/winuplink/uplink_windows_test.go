package winuplink

import (
	"net/netip"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

func TestSelectAdapterIgnoresVPNAndFollowsDefaultRoute(t *testing.T) {
	adapter := func(id uint32, kind winipcfg.IfType, metric uint32) *winipcfg.IPAdapterAddresses {
		raw := &windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: [4]byte{192, 0, 2, byte(id)}}
		return &winipcfg.IPAdapterAddresses{IfIndex: id, LUID: winipcfg.LUID(id), IfType: kind, OperStatus: winipcfg.IfOperStatusUp,
			Ipv4Metric: metric, FirstUnicastAddress: &windows.IpAdapterUnicastAddress{
				Address:  windows.SocketAddress{Sockaddr: (*syscall.RawSockaddrAny)(unsafe.Pointer(raw)), SockaddrLength: int32(unsafe.Sizeof(*raw))},
				DadState: int32(winipcfg.DadStatePreferred), OnLinkPrefixLength: 24,
			}}
	}
	ethernet := adapter(10, winipcfg.IfTypeEthernetCSMACD, 20)
	wifi := adapter(20, windows.IF_TYPE_IEEE80211, 30)
	vpn := adapter(30, winipcfg.IfTypePPP, 1)
	adapters := []*winipcfg.IPAdapterAddresses{vpn, wifi, ethernet}
	var routes []winipcfg.MibIPforwardRow2
	for _, a := range adapters {
		route := winipcfg.MibIPforwardRow2{InterfaceLUID: a.LUID, ValidLifetime: 100}
		if err := route.DestinationPrefix.SetPrefix(netip.MustParsePrefix("0.0.0.0/0")); err != nil {
			t.Fatal(err)
		}
		routes = append(routes, route)
	}
	before := selectAdapter(adapters, routes)
	if before == nil || before.IPv4 != 10 {
		t.Fatalf("initial adapter: %+v", before)
	}
	routes[2].Metric = 15
	after := selectAdapter(adapters, routes)
	if after == nil || after.IPv4 != 20 || after.Fingerprint == before.Fingerprint {
		t.Fatalf("handover: %+v", after)
	}
	wifi.OperStatus = winipcfg.IfOperStatusDown
	ethernet.OperStatus = winipcfg.IfOperStatusDown
	if got := selectAdapter(adapters, routes); got != nil {
		t.Fatalf("VPN selected as underlay: %+v", got)
	}
}
