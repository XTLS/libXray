//go:build windows || (linux && !android)

package dns

import (
	"errors"
	"net"
	"slices"
	"syscall"

	"github.com/xtls/xray-core/transport/internet"
)

func newDesktopResolver(server string) (*net.Resolver, error) {
	return resolverWithDialer(server, &net.Dialer{Timeout: resolverTimeout, Control: controlDNSSocket})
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
