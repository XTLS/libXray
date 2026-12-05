// Package winuplink identifies the underlay used by the Windows system VPN.
package winuplink

// Adapter holds separate IP Helper interface indices for the two socket families.
type Adapter struct {
	IPv4, IPv6  uint32
	Fingerprint string
}

// Fingerprint is empty while there is no eligible default route.
func Fingerprint() (string, error) {
	adapter, err := Current()
	if err != nil || adapter == nil {
		return "", err
	}
	return adapter.Fingerprint, nil
}
