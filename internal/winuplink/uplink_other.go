//go:build !windows

package winuplink

import "errors"

func Current() (*Adapter, error) {
	return nil, errors.New("Windows VPN uplink is unavailable on this platform")
}
