//go:build android

package libXray

import (
	"errors"

	c "github.com/xtls/libxray/controller"
	"github.com/xtls/libxray/dns"
	"github.com/xtls/libxray/xray"
)

type DialerController interface {
	ProtectFd(int) bool
}

// SetDNS installs an Android VPN-aware process resolver. server must be an IP
// endpoint such as 8.8.8.8:53 or [2001:4860:4860::8888]:53.
func SetDNS(controller DialerController, server string) error {
	if controller == nil {
		return errors.New("dns dialer controller is nil")
	}
	return dns.SetDNS(server, func(fd uintptr) bool {
		return controller.ProtectFd(int(fd))
	})
}

// ResetDNS restores the resolver that was active before SetDNS.
func ResetDNS() {
	dns.ResetDNS()
}

// ProcessFinder -> implemented by apps to resolve UID from connection details.
// See RegisterProcessFinder.
type ProcessFinder interface {
	// FindProcessByConnection -> returns UID owning the connection, or -1.
	FindProcessByConnection(network, srcIP string, srcPort int, destIP string, destPort int) int
}

// TunFlowAdmission decides whether an incoming TUN flow may be dispatched.
// Returning false closes the flow before routing.
type TunFlowAdmission interface {
	// Admit receives the protocol ("tcp" or "udp") and numeric IP endpoints.
	Admit(network, srcIP string, srcPort int, destIP string, destPort int) bool
}

// SetTunFlowAdmission sets the admission callback for incoming TUN flows.
// Pass nil to clear it. The callback is applied before Start on future
// runXray calls and updated immediately on any currently running managed
// instance.
func SetTunFlowAdmission(admission TunFlowAdmission) {
	if admission == nil {
		xray.SetTunFlowAdmission(nil)
		return
	}
	xray.SetTunFlowAdmission(adaptTunFlowAdmission(admission.Admit))
}

func RegisterDialerController(controller DialerController) {
	c.RegisterDialerController(func(fd uintptr) bool {
		return controller.ProtectFd(int(fd))
	})
}

func RegisterListenerController(controller DialerController) {
	c.RegisterListenerController(func(fd uintptr) bool {
		return controller.ProtectFd(int(fd))
	})
}

// RegisterProcessFinder -> registers process finder for per-app routing.
// Pass nil to unregister.
// sdkVersion = Build.VERSION.SDK_INT.
// On API < 30, /proc/net/* parsing is used automatically; the Java callback
// is only called on API 30+.
func RegisterProcessFinder(finder ProcessFinder, sdkVersion int) {
	if finder == nil {
		c.RegisterProcessFinder(nil, 0)
		return
	}

	c.RegisterProcessFinder(func(network, srcIP string, srcPort int, destIP string, destPort int) int {
		return finder.FindProcessByConnection(network, srcIP, srcPort, destIP, destPort)
	}, sdkVersion)
}
