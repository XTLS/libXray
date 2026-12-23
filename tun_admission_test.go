package libXray

import (
	"net"
	"testing"

	xnet "github.com/xtls/xray-core/common/net"
)

func TestAdaptTunFlowAdmission(t *testing.T) {
	if adaptTunFlowAdmission(nil) != nil {
		t.Fatal("expected nil callback to adapt to nil FlowAdmission")
	}

	type tuple struct {
		network string
		srcIP   string
		srcPort int
		dstIP   string
		dstPort int
	}

	var calls []tuple
	allow := true
	admit := adaptTunFlowAdmission(func(network, srcIP string, srcPort int, destIP string, destPort int) bool {
		calls = append(calls, tuple{
			network: network,
			srcIP:   srcIP,
			srcPort: srcPort,
			dstIP:   destIP,
			dstPort: destPort,
		})
		return allow
	})

	// IPv4 TCP
	if !admit(
		xnet.TCPDestination(xnet.IPAddress(net.IPv4(198, 18, 0, 1)), 49152),
		xnet.TCPDestination(xnet.IPAddress(net.IPv4(192, 0, 2, 1)), 443),
	) {
		t.Fatal("expected IPv4 TCP flow to be allowed")
	}

	// IPv6 UDP — addresses must be bare numeric IPs without square brackets.
	allow = false
	if admit(
		xnet.UDPDestination(xnet.IPAddress(net.ParseIP("fd00::1")), 49153),
		xnet.UDPDestination(xnet.IPAddress(net.ParseIP("2001:db8::2")), 53),
	) {
		t.Fatal("expected IPv6 UDP flow to be denied when callback returns false")
	}

	// IPv4-mapped IPv6 addresses should unmap to canonical IPv4 strings.
	allow = true
	if !admit(
		xnet.TCPDestination(xnet.IPAddress(net.ParseIP("::ffff:198.18.0.1")), 50000),
		xnet.TCPDestination(xnet.IPAddress(net.ParseIP("::ffff:192.0.2.9")), 8443),
	) {
		t.Fatal("expected IPv4-mapped IPv6 flow to be allowed")
	}

	// Unknown destination network falls back to source network.
	if !admit(
		xnet.UDPDestination(xnet.IPAddress(net.IPv4(198, 18, 0, 1)), 5353),
		xnet.Destination{Address: xnet.IPAddress(net.IPv4(192, 0, 2, 53)), Port: 53},
	) {
		t.Fatal("expected fallback network flow to be allowed")
	}

	want := []tuple{
		{network: "tcp", srcIP: "198.18.0.1", srcPort: 49152, dstIP: "192.0.2.1", dstPort: 443},
		{network: "udp", srcIP: "fd00::1", srcPort: 49153, dstIP: "2001:db8::2", dstPort: 53},
		{network: "tcp", srcIP: "198.18.0.1", srcPort: 50000, dstIP: "192.0.2.9", dstPort: 8443},
		{network: "udp", srcIP: "198.18.0.1", srcPort: 5353, dstIP: "192.0.2.53", dstPort: 53},
	}
	if len(calls) != len(want) {
		t.Fatalf("calls = %+v, want %+v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("call[%d] = %+v, want %+v", i, calls[i], want[i])
		}
	}

	// Non-IP or nil endpoints must be rejected before invoking the callback.
	before := len(calls)
	if admit(
		xnet.TCPDestination(xnet.DomainAddress("example.com"), 49152),
		xnet.TCPDestination(xnet.IPAddress(net.IPv4(192, 0, 2, 1)), 443),
	) {
		t.Fatal("expected domain source to be rejected")
	}
	if admit(
		xnet.TCPDestination(xnet.IPAddress(net.IPv4(198, 18, 0, 1)), 49152),
		xnet.Destination{Network: xnet.Network_TCP, Port: 443},
	) {
		t.Fatal("expected nil destination address to be rejected")
	}
	if admit(
		xnet.Destination{Address: xnet.IPAddress(net.IPv4(198, 18, 0, 1)), Port: 49152},
		xnet.Destination{Address: xnet.IPAddress(net.IPv4(192, 0, 2, 1)), Port: 443},
	) {
		t.Fatal("expected unknown network to be rejected")
	}
	if admit(
		xnet.Destination{Network: xnet.Network_UNIX, Address: xnet.IPAddress(net.IPv4(198, 18, 0, 1)), Port: 49152},
		xnet.Destination{Network: xnet.Network_UNIX, Address: xnet.IPAddress(net.IPv4(192, 0, 2, 1)), Port: 443},
	) {
		t.Fatal("expected non-TCP/UDP network to be rejected")
	}
	if len(calls) != before {
		t.Fatalf("invalid endpoints invoked callback: got %d calls, want %d", len(calls), before)
	}
}
