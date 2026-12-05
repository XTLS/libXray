package winuplink

import (
	"crypto/sha256"
	"fmt"
	"net/netip"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Current considers physical-network default routes. RAS/PPP and tunnel
// interfaces are excluded even when the VPN installs its own default route.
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
	return selectAdapter(adapters, routes), nil
}

func selectAdapter(adapters []*winipcfg.IPAdapterAddresses, routes []winipcfg.MibIPforwardRow2) *Adapter {
	byLUID := make(map[winipcfg.LUID]*winipcfg.IPAdapterAddresses)
	for _, a := range adapters {
		if a.OperStatus != winipcfg.IfOperStatusUp {
			continue
		}
		switch a.IfType {
		case winipcfg.IfTypeEthernetCSMACD, windows.IF_TYPE_IEEE80211, winipcfg.IfTypeWwanpp, winipcfg.IfTypeWwanpp2:
			byLUID[a.LUID] = a
		}
	}
	var best *Adapter
	var bestV4 bool
	var bestMetric uint64
	var bestLUID winipcfg.LUID
	for _, r := range routes {
		a := byLUID[r.InterfaceLUID]
		if a == nil || r.DestinationPrefix.PrefixLength != 0 || r.ValidLifetime == 0 || r.Loopback {
			continue
		}
		v4 := r.DestinationPrefix.Prefix().Addr().Is4()
		metric := uint64(r.Metric)
		if v4 {
			metric += uint64(a.Ipv4Metric)
		} else {
			metric += uint64(a.Ipv6Metric)
		}
		// Prefer a usable IPv4 default (the configured bootstrap DNS is IPv4),
		// then IPv6. A stable tie break avoids restarts on table reordering.
		if best != nil && (bestV4 && !v4 || bestV4 == v4 && (metric > bestMetric || metric == bestMetric && a.LUID >= bestLUID)) {
			continue
		}
		var ip4, ip6 netip.Prefix
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			addr, ok := netip.AddrFromSlice(u.Address.IP())
			addr = addr.Unmap()
			if !ok || !addr.IsGlobalUnicast() || u.DadState != int32(winipcfg.DadStatePreferred) {
				continue
			}
			dst := &ip6
			if addr.Is4() {
				dst = &ip4
			}
			if !dst.IsValid() || addr.Less(dst.Addr()) {
				*dst = netip.PrefixFrom(addr, int(u.OnLinkPrefixLength))
			}
		}
		if v4 && (!ip4.IsValid() || a.IfIndex == 0) || !v4 && (!ip6.IsValid() || a.IPv6IfIndex == 0) {
			continue
		}
		best = &Adapter{}
		if ip4.IsValid() {
			best.IPv4 = a.IfIndex
		}
		if ip6.IsValid() {
			best.IPv6 = a.IPv6IfIndex
		}
		// Expose an opaque comparison key, keeping local addresses out of Flutter.
		key := fmt.Sprintf("%s/%s/%d/%d/%s/%s", a.AdapterName(), a.NetworkGUID.String(), best.IPv4, best.IPv6, ip4, ip6)
		best.Fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
		bestV4, bestMetric, bestLUID = v4, metric, a.LUID
	}
	return best
}
