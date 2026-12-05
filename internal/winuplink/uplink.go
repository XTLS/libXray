// Package winuplink identifies the underlay used by the Windows system VPN.
package winuplink

// Adapter holds the default uplink's IP Helper index for each socket family.
// The indices can refer to different network adapters.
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
