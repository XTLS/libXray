package dns

import (
	"errors"
	"fmt"
	"math/bits"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/xtls/libxray/internal/winuplink"
	"github.com/xtls/xray-core/transport/internet"
	"golang.org/x/sys/windows"
)

var (
	windowsSessionMu sync.Mutex
	sessionUplink    atomic.Pointer[winuplink.Adapter]
)

// SetDNS selects Windows uplinks for the resolver and Xray before Core startup.
func SetDNS(server string) error {
	resolver, err := newDesktopResolver(server)
	if err != nil {
		return err
	}
	host, _, _ := net.SplitHostPort(server)
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	ip = ip.Unmap()
	windowsSessionMu.Lock()
	defer windowsSessionMu.Unlock()
	uplink, err := winuplink.Current()
	if err != nil {
		return err
	}
	if uplink == nil {
		uplink = &winuplink.Adapter{}
	}
	if !ip.IsLoopback() && (ip.Is4() && uplink.IPv4 == 0 || ip.Is6() && uplink.IPv6 == 0) {
		return fmt.Errorf("no Windows VPN default route for DNS server %s", ip)
	}
	if sessionUplink.Load() == nil {
		if err := internet.RegisterDialerController(controlWindowsSocket); err != nil {
			// Xray appends the callback before checking for a custom system dialer.
			removeWindowsController()
			return err
		}
	}
	sessionUplink.Store(uplink)
	installDefaultResolver(resolver)
	return nil
}

// ResetDNS releases this session's controller after Core shutdown.
func ResetDNS() {
	windowsSessionMu.Lock()
	defer windowsSessionMu.Unlock()
	restoreDefaultResolver()
	if sessionUplink.Swap(nil) != nil {
		removeWindowsController()
	}
}

func removeWindowsController() {
	// Xray exposes the controller list but has no unregister API. Match our
	// named function, so controllers installed by other packages survive reset.
	own := reflect.ValueOf(controlWindowsSocket).Pointer()
	internet.ControllersLock.Lock()
	defer internet.ControllersLock.Unlock()
	internet.Controllers = slices.DeleteFunc(slices.Clone(internet.Controllers), func(c func(string, string, syscall.RawConn) error) bool {
		return reflect.ValueOf(c).Pointer() == own
	})
}

func controlWindowsSocket(network, address string, conn syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	dest, _ := netip.ParseAddr(host)
	if strings.HasPrefix(network, "unix") || dest.Unmap().IsLoopback() || strings.EqualFold(host, "localhost") {
		return nil
	}
	uplink := sessionUplink.Load()
	if uplink == nil {
		return errors.New("Windows VPN uplink controller is unavailable")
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
		if uplink.IPv4 == 0 {
			// A generic UDP dial to IPv6 may be dual-stack. Restrict it to the
			// bound family when there is no IPv4 uplink.
			return windows.SetsockoptInt(fd, windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, 1)
		}
		fallthrough
	case "tcp4", "udp4", "ip4":
		return bind(windows.IPPROTO_IP, unicastInterface, windows.IP_MULTICAST_IF, bits.ReverseBytes32(uplink.IPv4))
	default:
		return fmt.Errorf("unsupported Windows VPN socket network %q", network)
	}
}
