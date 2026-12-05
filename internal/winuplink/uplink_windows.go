package winuplink

import (
	"crypto/sha256"
	"fmt"
	"net/netip"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Current selects each family's default route from eligible Windows uplinks.
func Current() (*Adapter, error) {
	adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, 0)
	if err == windows.ERROR_NO_DATA {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	routes, err := winipcfg.GetIPForwardTable2(windows.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	interfaces, err := winipcfg.GetIfTable2Ex(winipcfg.MibIfEntryNormalWithoutStatistics)
	if err != nil {
		return nil, err
	}
	return selectAdapter(adapters, routes, eligibleUplinks(interfaces, hyperVPorts())), nil
}

// A host vEthernet port can own the default route of an external Hyper-V
// switch. VMSMP records its interface GUID independently of its display name.
func hyperVPorts() map[windows.GUID]bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\VMSMP\Parameters\NicList`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil
	}
	ports := make(map[windows.GUID]bool)
	for _, name := range names {
		port, err := registry.OpenKey(key, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		device, _, err := port.GetStringValue("DeviceGuid")
		port.Close()
		if err != nil {
			continue
		}
		guid, err := windows.GUIDFromString(device[strings.LastIndexByte(device, '\\')+1:])
		if err == nil {
			ports[guid] = true
		}
	}
	return ports
}

func eligibleUplinks(interfaces []winipcfg.MibIfRow2, hyperV map[windows.GUID]bool) map[winipcfg.LUID]bool {
	eligible := make(map[winipcfg.LUID]bool)
	for _, iface := range interfaces {
		flags := iface.InterfaceAndOperStatusFlags
		if iface.TunnelType != winipcfg.TunnelTypeNone || flags&winipcfg.IAOSFFilterInterface != 0 {
			continue
		}
		switch iface.Type {
		case winipcfg.IfTypeEthernetCSMACD, windows.IF_TYPE_IEEE80211, winipcfg.IfTypeWwanpp, winipcfg.IfTypeWwanpp2:
			if flags&winipcfg.IAOSFHardwareInterface != 0 || (iface.Type == winipcfg.IfTypeEthernetCSMACD && hyperV[iface.InterfaceGUID]) {
				eligible[iface.InterfaceLUID] = true
			}
		}
	}
	return eligible
}

type defaultRoute struct {
	adapter *winipcfg.IPAdapterAddresses
	index   uint32
	metric  uint64
	prefix  netip.Prefix
}

func (r defaultRoute) key() string {
	if r.adapter == nil {
		return ""
	}
	return fmt.Sprintf("%s/%s/%d/%d/%s", r.adapter.AdapterName(), r.adapter.NetworkGUID.String(), r.adapter.LUID, r.index, r.prefix)
}

func selectAdapter(adapters []*winipcfg.IPAdapterAddresses, routes []winipcfg.MibIPforwardRow2, eligible map[winipcfg.LUID]bool) *Adapter {
	byLUID := make(map[winipcfg.LUID]*winipcfg.IPAdapterAddresses)
	for _, a := range adapters {
		if a.OperStatus == winipcfg.IfOperStatusUp && eligible[a.LUID] {
			byLUID[a.LUID] = a
		}
	}
	var ipv4, ipv6 defaultRoute
	for _, r := range routes {
		a := byLUID[r.InterfaceLUID]
		if a == nil || r.DestinationPrefix.PrefixLength != 0 || r.ValidLifetime == 0 || r.Loopback {
			continue
		}
		v4 := r.DestinationPrefix.Prefix().Addr().Is4()
		best, index, interfaceMetric := &ipv6, a.IPv6IfIndex, a.Ipv6Metric
		if v4 {
			best, index, interfaceMetric = &ipv4, a.IfIndex, a.Ipv4Metric
		}
		metric := uint64(r.Metric) + uint64(interfaceMetric)
		if index == 0 || best.adapter != nil && (metric > best.metric || metric == best.metric && a.LUID >= best.adapter.LUID) {
			continue
		}
		var prefix netip.Prefix
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			addr, ok := netip.AddrFromSlice(u.Address.IP())
			addr = addr.Unmap()
			if !ok || addr.Is4() != v4 || !addr.IsGlobalUnicast() || u.DadState != int32(winipcfg.DadStatePreferred) {
				continue
			}
			if !prefix.IsValid() || addr.Less(prefix.Addr()) {
				prefix = netip.PrefixFrom(addr, int(u.OnLinkPrefixLength))
			}
		}
		if prefix.IsValid() {
			*best = defaultRoute{adapter: a, index: index, metric: metric, prefix: prefix}
		}
	}
	if ipv4.adapter == nil && ipv6.adapter == nil {
		return nil
	}
	key := sha256.Sum256([]byte(ipv4.key() + "|" + ipv6.key()))
	return &Adapter{IPv4: ipv4.index, IPv6: ipv6.index, Fingerprint: fmt.Sprintf("%x", key)}
}
