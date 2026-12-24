package share

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

var errWireGuardLink = errors.New("unsupported or invalid WireGuard share link")

const defaultWireGuardPort uint16 = 2408

type wireGuardSettingsJSON struct {
	SecretKey string              `json:"secretKey"`
	Address   []string            `json:"address,omitempty"`
	Peers     []wireGuardPeerJSON `json:"peers"`
	MTU       int32               `json:"mtu,omitempty"`
	Reserved  []int               `json:"reserved,omitempty"`
	RemoteDNS []string            `json:"remoteDNS,omitempty"`
}

type wireGuardPeerJSON struct {
	PublicKey    string   `json:"publicKey"`
	PreSharedKey string   `json:"preSharedKey,omitempty"`
	Endpoint     string   `json:"endpoint"`
	KeepAlive    uint32   `json:"keepAlive,omitempty"`
	AllowedIPs   []string `json:"allowedIPs,omitempty"`
}

// parseWireGuardShareLink parses wireguard:// and wg:// share URIs aligned with
// v2rayN's WireguardFmt.Resolve.
func parseWireGuardShareLink(text string) (*conf.OutboundDetourConfig, error) {
	parsed, host, port, err := parseShareURIHostPort(text)
	if err != nil {
		return nil, err
	}
	secretKey := strings.TrimSpace(decodedUserInfo(parsed.URL))
	if secretKey == "" {
		return nil, errWireGuardLink
	}
	publicKey := strings.TrimSpace(parsed.Query.GetPercentDecoded("publickey"))
	if publicKey == "" {
		return nil, errWireGuardLink
	}
	presharedKey := strings.TrimSpace(parsed.Query.GetPercentDecoded("presharedkey"))
	if presharedKey == "" {
		presharedKey = strings.TrimSpace(parsed.Query.GetPercentDecoded("psk"))
	}

	addressRaw := parsed.Query.Get("address")
	if addressRaw == "" {
		addressRaw = parsed.Query.Get("ip")
	}
	addresses := splitTrimmedCSV(addressRaw)

	var reserved []int
	if rawReserved := strings.TrimSpace(parsed.Query.GetPercentDecoded("reserved")); rawReserved != "" {
		reserved, err = parseWireGuardReserved(rawReserved)
		if err != nil {
			return nil, err
		}
	}

	var mtu int32
	if rawMTU := strings.TrimSpace(parsed.Query.Get("mtu")); rawMTU != "" {
		val, err := strconv.ParseInt(rawMTU, 10, 32)
		if err != nil || val < 0 {
			return nil, errWireGuardLink
		}
		if val > 0 {
			mtu = int32(val)
		}
	}

	var keepAlive uint32
	if rawKA := strings.TrimSpace(parsed.Query.Get("keepalive")); rawKA != "" {
		val, err := strconv.ParseUint(rawKA, 10, 32)
		if err != nil {
			return nil, errWireGuardLink
		}
		keepAlive = uint32(val)
	}

	dns := filterValidIPs(splitTrimmedCSV(parsed.Query.Get("dns")))

	var stream *conf.StreamConfig
	if fmJSON := strings.TrimSpace(parsed.Query.Get("fm")); fmJSON != "" {
		var finalMask *conf.FinalMask
		if err := json.Unmarshal([]byte(fmJSON), &finalMask); err != nil {
			return nil, err
		}
		stream = &conf.StreamConfig{FinalMask: finalMask}
	}

	endpoint := net.JoinHostPort(host, strconv.Itoa(int(port)))
	return buildWireGuardOutbound(parsed.Fragment, wireGuardSettingsJSON{
		SecretKey: secretKey,
		Address:   addresses,
		Peers: []wireGuardPeerJSON{{
			PublicKey:    publicKey,
			PreSharedKey: presharedKey,
			Endpoint:     endpoint,
			KeepAlive:    keepAlive,
		}},
		MTU:       mtu,
		Reserved:  reserved,
		RemoteDNS: dns,
	}, stream)
}

func buildWireGuardOutbound(
	name string,
	settings wireGuardSettingsJSON,
	stream *conf.StreamConfig,
) (*conf.OutboundDetourConfig, error) {
	return newShareOutbound("wireguard", name, settings, stream)
}

func looksLikeWireGuardConfig(text string) bool {
	hasInterface := false
	hasPeer := false
	for rawLine := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if strings.EqualFold(trimmed, "[Interface]") {
			hasInterface = true
		} else if strings.EqualFold(trimmed, "[Peer]") {
			hasPeer = true
		}
		if hasInterface && hasPeer {
			return true
		}
	}
	return false
}

// parseWireGuardConfig parses wg-quick INI configs ([Interface] + [Peer] blocks),
// aligned with v2rayN's WireguardFmt.ResolveConfig.
func parseWireGuardConfig(text string) ([]conf.OutboundDetourConfig, error) {
	iface := make(map[string]string)
	var peers []map[string]string
	current := iface

	for rawLine := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.EqualFold(trimmed, "[Interface]") {
			current = iface
			continue
		}
		if strings.EqualFold(trimmed, "[Peer]") {
			peer := make(map[string]string)
			peers = append(peers, peer)
			current = peer
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			continue
		}

		key, val, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = stripINIComment(val)
		if key == "" {
			continue
		}
		if (key == "address" || key == "dns" || key == "allowedips") && current[key] != "" {
			if val != "" {
				current[key] = current[key] + ", " + val
			}
		} else {
			current[key] = val
		}
	}

	privateKey := strings.TrimSpace(iface["privatekey"])
	if privateKey == "" || len(peers) == 0 {
		return nil, errWireGuardLink
	}
	addresses := splitTrimmedCSV(iface["address"])
	dns := filterValidIPs(splitTrimmedCSV(iface["dns"]))
	var mtu int32
	if rawMTU := strings.TrimSpace(iface["mtu"]); rawMTU != "" {
		if val, err := strconv.ParseInt(rawMTU, 10, 32); err == nil && val > 0 {
			mtu = int32(val)
		}
	}

	outbounds := make([]conf.OutboundDetourConfig, 0, len(peers))
	for i, peer := range peers {
		endpointRaw := strings.TrimSpace(peer["endpoint"])
		if endpointRaw == "" {
			continue
		}
		host, port, err := parseWireGuardEndpoint(endpointRaw)
		if err != nil {
			continue
		}
		publicKey := strings.TrimSpace(peer["publickey"])
		if publicKey == "" {
			continue
		}
		var reserved []int
		if rawReserved := strings.TrimSpace(peer["reserved"]); rawReserved != "" {
			reserved, err = parseWireGuardReserved(rawReserved)
			if err != nil {
				continue
			}
		}
		var keepAlive uint32
		if rawKA := strings.TrimSpace(peer["persistentkeepalive"]); rawKA != "" {
			if val, err := strconv.ParseUint(rawKA, 10, 32); err == nil {
				keepAlive = uint32(val)
			}
		}
		allowedIPs := splitTrimmedCSV(peer["allowedips"])

		ob, err := buildWireGuardOutbound(
			fmt.Sprintf("WireGuard Peer %d", i+1),
			wireGuardSettingsJSON{
				SecretKey: privateKey,
				Address:   addresses,
				Peers: []wireGuardPeerJSON{{
					PublicKey:    publicKey,
					PreSharedKey: strings.TrimSpace(peer["presharedkey"]),
					Endpoint:     net.JoinHostPort(host, strconv.Itoa(int(port))),
					KeepAlive:    keepAlive,
					AllowedIPs:   allowedIPs,
				}},
				MTU:       mtu,
				Reserved:  reserved,
				RemoteDNS: dns,
			},
			nil,
		)
		if err == nil {
			outbounds = append(outbounds, *ob)
		}
	}
	if len(outbounds) == 0 {
		return nil, errWireGuardLink
	}
	return outbounds, nil
}

func stripINIComment(val string) string {
	if idx := strings.IndexAny(val, "#;"); idx >= 0 {
		val = val[:idx]
	}
	return strings.TrimSpace(val)
}

// parseWireGuardEndpoint parses host:port or [ipv6]:port, defaulting port to
// 2408 when omitted (matching v2rayN's WireguardFmt.TryParseEndpoint).
func parseWireGuardEndpoint(endpoint string) (string, uint16, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", 0, errWireGuardLink
	}
	if strings.HasPrefix(endpoint, "[") {
		closeIdx := strings.IndexByte(endpoint, ']')
		if closeIdx <= 1 {
			return "", 0, errWireGuardLink
		}
		host := strings.TrimSpace(endpoint[1:closeIdx])
		if host == "" {
			return "", 0, errWireGuardLink
		}
		tail := strings.TrimSpace(endpoint[closeIdx+1:])
		if tail == "" {
			return host, defaultWireGuardPort, nil
		}
		if !strings.HasPrefix(tail, ":") {
			return "", 0, errWireGuardLink
		}
		port, err := parseSharePort(tail[1:])
		if err != nil {
			return "", 0, err
		}
		return host, port, nil
	}
	if _, err := netip.ParseAddr(endpoint); err == nil {
		return endpoint, defaultWireGuardPort, nil
	}
	lastColon := strings.LastIndexByte(endpoint, ':')
	if lastColon <= 0 {
		return endpoint, defaultWireGuardPort, nil
	}
	host := strings.TrimSpace(endpoint[:lastColon])
	portText := strings.TrimSpace(endpoint[lastColon+1:])
	if host == "" {
		return "", 0, errWireGuardLink
	}
	port, err := parseSharePort(portText)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

func parseWireGuardReserved(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if strings.ContainsRune(raw, ',') {
		parts := strings.Split(raw, ",")
		if len(parts) != 3 {
			return nil, errWireGuardLink
		}
		out := make([]int, 3)
		for i, p := range parts {
			val, err := strconv.ParseUint(strings.TrimSpace(p), 10, 8)
			if err != nil {
				return nil, errWireGuardLink
			}
			out[i] = int(val)
		}
		return out, nil
	}
	decoded, err := decodeBase64Text(raw)
	if err != nil || len(decoded) != 3 {
		return nil, errWireGuardLink
	}
	return []int{int(decoded[0]), int(decoded[1]), int(decoded[2])}, nil
}

func splitTrimmedCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func filterValidIPs(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	var out []string
	for _, value := range values {
		if _, err := netip.ParseAddr(value); err == nil {
			out = append(out, value)
		}
	}
	return out
}

func wireguardShareLink(proxy conf.OutboundDetourConfig) (*url.URL, error) {
	settings, err := decodeOutboundSettings[conf.WireGuardConfig](proxy)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(settings.SecretKey) == "" || len(settings.Peers) != 1 || settings.NoKernelTun {
		return nil, errWireGuardLink
	}
	peer := settings.Peers[0]
	if peer == nil || strings.TrimSpace(peer.PublicKey) == "" || strings.TrimSpace(peer.Endpoint) == "" {
		return nil, errWireGuardLink
	}
	for _, allowed := range peer.AllowedIPs {
		trimmed := strings.TrimSpace(allowed)
		if trimmed != "" && trimmed != "0.0.0.0/0" && trimmed != "::/0" && trimmed != "::0/0" {
			return nil, errWireGuardLink
		}
	}
	if proxy.StreamSetting != nil {
		remaining := *proxy.StreamSetting
		remaining.FinalMask = nil
		if remaining.Network != nil && resolveShareNetwork(string(*remaining.Network)) == "raw" {
			remaining.Network = nil
		}
		if remaining.Method != nil && resolveShareNetwork(string(*remaining.Method)) == "raw" {
			remaining.Method = nil
		}
		if sec := strings.ToLower(strings.TrimSpace(remaining.Security)); sec == "" || sec == "none" {
			remaining.Security = ""
		}
		if !reflect.DeepEqual(remaining, conf.StreamConfig{}) {
			return nil, errWireGuardLink
		}
	}
	host, port, err := splitHostPortStrict(peer.Endpoint)
	if err != nil {
		return nil, err
	}

	link := &url.URL{
		Scheme:   "wireguard",
		User:     url.User(settings.SecretKey),
		Host:     net.JoinHostPort(host, strconv.Itoa(int(port))),
		Fragment: getOutboundName(proxy),
	}

	query := ""
	query = addQuery(query, "publickey", peer.PublicKey)
	if peer.PreSharedKey != "" {
		query = addQuery(query, "presharedkey", peer.PreSharedKey)
	}
	if len(settings.Reserved) == 3 {
		query = addQuery(query, "reserved", fmt.Sprintf("%d,%d,%d", settings.Reserved[0], settings.Reserved[1], settings.Reserved[2]))
	} else if len(settings.Reserved) != 0 {
		return nil, errWireGuardLink
	}
	if len(settings.Address) > 0 {
		query = addQuery(query, "address", strings.Join(settings.Address, ","))
	}
	if settings.MTU > 0 {
		query = addQuery(query, "mtu", strconv.Itoa(int(settings.MTU)))
	}
	if peer.KeepAlive > 0 {
		query = addQuery(query, "keepalive", strconv.FormatUint(uint64(peer.KeepAlive), 10))
	}
	if len(settings.DNS) > 0 {
		query = addQuery(query, "dns", strings.Join(settings.DNS, ","))
	}
	if proxy.StreamSetting != nil && proxy.StreamSetting.FinalMask != nil {
		fmBytes, err := json.Marshal(proxy.StreamSetting.FinalMask)
		if err == nil {
			query = addQuery(query, "fm", string(fmBytes))
		}
	}
	link.RawQuery = query
	return link, nil
}
