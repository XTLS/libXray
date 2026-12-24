package share

import (
	"encoding/base64"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// FixWindowsReturn normalizes CRLF to LF.
func FixWindowsReturn(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// stripUTF8BOM removes a leading UTF-8 BOM if present.
func stripUTF8BOM(s string) string {
	return strings.TrimPrefix(s, "\uFEFF")
}

// decodeBase64Text decodes standard or URL-safe base64 (with optional missing padding).
func decodeBase64Text(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", base64.CorruptInputError(0)
	}
	if b, err := base64.StdEncoding.DecodeString(text); err == nil {
		return string(b), nil
	}
	// URL-safe alphabet, with padding
	if b, err := base64.URLEncoding.DecodeString(text); err == nil {
		return string(b), nil
	}
	// Normalize the URL-safe alphabet, strip embedded whitespace, and restore missing padding.
	s := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		case '-':
			return '+'
		case '_':
			return '/'
		default:
			return r
		}
	}, text)
	if pad := len(s) % 4; pad != 0 {
		s += strings.Repeat("=", 4-pad)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// https://github.com/XTLS/Xray-core/discussions/716

var shareSchemeParsers = map[string]func(string) (*conf.OutboundDetourConfig, error){
	"vless":     parseVLessShareLink,
	"vmess":     parseVMessShareLink,
	"socks":     parseSocksShareLink,
	"socks5":    parseSocksShareLink,
	"ss":        parseShadowsocksShareLink,
	"trojan":    parseTrojanShareLink,
	"hysteria2": parseHysteria2Link,
	"hy2":       parseHysteria2Link,
	"wireguard": parseWireGuardShareLink,
	"wg":        parseWireGuardShareLink,
}

func hasShareSchemeLine(text string) bool {
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(stripUTF8BOM(raw))
		scheme, _, found := strings.Cut(line, "://")
		if !found || scheme == "" || strings.ContainsAny(scheme, " \t#") {
			continue
		}
		if _, ok := shareSchemeParsers[strings.ToLower(scheme)]; ok {
			return true
		}
	}
	return false
}

func parseOutboundShareLink(text string) (*conf.OutboundDetourConfig, error) {
	scheme, _, found := strings.Cut(text, "://")
	if !found || scheme == "" {
		return nil, errInvalidShareURI
	}
	parser, ok := shareSchemeParsers[strings.ToLower(scheme)]
	if !ok {
		return nil, fmt.Errorf("unsupported link scheme: %s", scheme)
	}
	return parser(text)
}

func parseSharePort(portStr string) (uint16, error) {
	port, err := strconv.ParseUint(strings.TrimSpace(portStr), 10, 16)
	if err != nil || port == 0 {
		return 0, fmt.Errorf("invalid port: %q", portStr)
	}
	return uint16(port), nil
}

func splitHostPortStrict(hostPort string) (string, uint16, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(hostPort))
	if err != nil {
		return "", 0, err
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", 0, fmt.Errorf("missing host")
	}
	port, err := parseSharePort(portStr)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

func parseVLessShareLink(text string) (*conf.OutboundDetourConfig, error) {
	parsed, err := parseShareURI(text)
	if err != nil {
		return nil, err
	}
	host := parsed.URL.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing vless host")
	}
	port, err := parseSharePort(parsed.URL.Port())
	if err != nil {
		return nil, err
	}

	outbound := &conf.OutboundDetourConfig{Protocol: "vless"}
	setOutboundName(outbound, parsed.Fragment)

	settings := &conf.VLessOutboundConfig{
		Address: parseAddress(host),
		Port:    port,
		Id:      decodedUserInfo(parsed.URL),
	}
	if flow := strings.TrimSpace(parsed.Query.Get("flow")); flow != "" {
		settings.Flow = flow
	}
	if enc := strings.TrimSpace(parsed.Query.Get("encryption")); enc != "" {
		if strings.EqualFold(enc, "none") {
			settings.Encryption = "none"
		} else {
			settings.Encryption = enc
		}
	} else {
		settings.Encryption = "none"
	}

	settingsRawMessage, err := marshalRawObjectOmitNull(settings)
	if err != nil {
		return nil, err
	}
	outbound.Settings = &settingsRawMessage

	streamSettings, err := streamSettingsFromParsedURI(parsed)
	if err != nil {
		return nil, err
	}
	outbound.StreamSetting = streamSettings
	return outbound, nil
}

func parseTrojanShareLink(text string) (*conf.OutboundDetourConfig, error) {
	parsed, err := parseShareURI(text)
	if err != nil {
		return nil, err
	}
	host := parsed.URL.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing trojan host")
	}
	port, err := parseSharePort(parsed.URL.Port())
	if err != nil {
		return nil, err
	}

	outbound := &conf.OutboundDetourConfig{Protocol: "trojan"}
	setOutboundName(outbound, parsed.Fragment)

	settings := &conf.TrojanClientConfig{
		Address:  parseAddress(host),
		Port:     port,
		Password: decodedUserInfo(parsed.URL),
	}

	settingsRawMessage, err := marshalRawObjectOmitNull(settings)
	if err != nil {
		return nil, err
	}
	outbound.Settings = &settingsRawMessage

	streamSettings, err := streamSettingsFromParsedURI(parsed)
	if err != nil {
		return nil, err
	}
	outbound.StreamSetting = streamSettings
	return outbound, nil
}
