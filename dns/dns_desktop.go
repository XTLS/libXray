//go:build windows || (linux && !android)

package dns

import (
	"errors"
	"net"
	"slices"
	"syscall"

	"github.com/xtls/xray-core/transport/internet"
)

// SetDNS routes each new process DNS socket through the same dialer
// controllers as Xray. Linux registers its TUN controller during Core start.
func SetDNS(server string) error {
	resolver, err := resolverWithDialer(server, &net.Dialer{Timeout: resolverTimeout, Control: controlDNSSocket})
	if err != nil {
		return err
	}
	installDefaultResolver(resolver)
	return nil
}

func controlDNSSocket(network, address string, conn syscall.RawConn) error {
	internet.ControllersLock.Lock()
	controllers := slices.Clone(internet.Controllers)
	internet.ControllersLock.Unlock()
	if len(controllers) == 0 {
		return errors.New("VPN uplink controller is unavailable")
	}
	for _, control := range controllers {
		if err := control(network, address, conn); err != nil {
			return err
		}
	}
	return nil
}

// ResetDNS restores the resolver that was active before SetDNS.
func ResetDNS() {
	restoreDefaultResolver()
}
