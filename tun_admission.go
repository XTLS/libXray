package libXray

import (
	"net/netip"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/proxy/tun"
)

func adaptTunFlowAdmission(
	admit func(network, srcIP string, srcPort int, destIP string, destPort int) bool,
) tun.FlowAdmission {
	if admit == nil {
		return nil
	}
	return func(source, destination xnet.Destination) bool {
		srcIP, ok := numericIPString(source.Address)
		if !ok {
			return false
		}
		dstIP, ok := numericIPString(destination.Address)
		if !ok {
			return false
		}
		network := destination.Network
		if network == xnet.Network_Unknown {
			network = source.Network
		}
		if network != xnet.Network_TCP && network != xnet.Network_UDP {
			return false
		}
		return admit(network.SystemString(), srcIP, int(source.Port), dstIP, int(destination.Port))
	}
}

func numericIPString(address xnet.Address) (string, bool) {
	if address == nil || !address.Family().IsIP() {
		return "", false
	}
	ip, ok := netip.AddrFromSlice(address.IP())
	if !ok {
		return "", false
	}
	return ip.Unmap().String(), true
}
