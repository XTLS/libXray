//go:build linux && !android

package main

import "github.com/xtls/libxray/dns"

func setSessionDNS(server string) error { return dns.SetDNS(server) }
