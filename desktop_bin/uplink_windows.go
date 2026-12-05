package main

import (
	"errors"
	"fmt"
	"math/bits"
	"net"
	"net/netip"
	"strings"
	"syscall"

	"github.com/xtls/libxray/dns"
	"github.com/xtls/libxray/internal/winuplink"
	"github.com/xtls/xray-core/transport/internet"
	"golang.org/x/sys/windows"
)

// A system VPN can launch this process from a saved profile. Select the current
// adapter before the Core or its DNS resolver opens remote sockets.
func setSessionDNS(server string) error {
	uplink, err := winuplink.Current()
	if err != nil {
		return err
	}
	if uplink == nil {
		return errors.New("no physical Windows VPN default route")
	}
	if err := internet.RegisterDialerController(func(network, address string, conn syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			host = address
		}
		dest, _ := netip.ParseAddr(host)
		if strings.HasPrefix(network, "unix") || dest.Unmap().IsLoopback() || strings.EqualFold(host, "localhost") {
			return nil
		}
		var bindErr error
		err = conn.Control(func(fd uintptr) { bindErr = bindUplink(windows.Handle(fd), network, uplink) })
		if err != nil {
			return err
		}
		if bindErr != nil {
			return internet.NewBindError(bindErr)
		}
		return nil
	}); err != nil {
		return err
	}
	return dns.SetDNS(server)
}

// Both IP_UNICAST_IF and IPV6_UNICAST_IF use Winsock option 31.
const unicastInterface = 31

func bindUplink(fd windows.Handle, network string, uplink *winuplink.Adapter) error {
	udp := strings.HasPrefix(network, "udp")
	bind := func(level, unicast, multicast int, index uint32) error {
		if index == 0 {
			return fmt.Errorf("Windows VPN uplink unavailable for %s", network)
		}
		if err := windows.SetsockoptInt(fd, level, unicast, int(int32(index))); err != nil {
			return err
		}
		if udp {
			return windows.SetsockoptInt(fd, level, multicast, int(int32(index)))
		}
		return nil
	}
	family, _, _ := strings.Cut(network, ":")
	switch family {
	case "tcp6", "udp6", "ip6":
		if err := bind(windows.IPPROTO_IPV6, unicastInterface, windows.IPV6_MULTICAST_IF, uplink.IPv6); err != nil {
			return err
		}
		if !udp {
			return nil
		}
		v6Only, err := windows.GetsockoptInt(fd, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY)
		if err != nil || v6Only != 0 {
			return err
		}
		// Xray retries an IPv4-only UDP socket on BindError if a dual-stack
		// socket cannot be pinned for both families.
		fallthrough
	case "tcp4", "udp4", "ip4":
		return bind(windows.IPPROTO_IP, unicastInterface, windows.IP_MULTICAST_IF, bits.ReverseBytes32(uplink.IPv4))
	default:
		return fmt.Errorf("unsupported Windows VPN socket network %q", network)
	}
}
