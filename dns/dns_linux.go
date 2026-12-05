//go:build linux && !android

package dns

// SetDNS routes process DNS sockets through the TUN controller registered at Core startup.
func SetDNS(server string) error {
	resolver, err := newDesktopResolver(server)
	if err != nil {
		return err
	}
	installDefaultResolver(resolver)
	return nil
}

// ResetDNS restores the resolver that was active before SetDNS.
func ResetDNS() { restoreDefaultResolver() }
