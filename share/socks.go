package share

import (
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// parseSocksShareLink supports all v2rayN SOCKS URI variants:
//   - socks://user:pass@host:port#remark
//   - socks://BASE64(user:pass)@host:port#remark
//   - socks://host:port#remark
//   - socks://BASE64(user:pass@host:port)#remark (legacy Telegram/v2rayN form)
//   - socks5://... (alias)
func parseSocksShareLink(text string) (*conf.OutboundDetourConfig, error) {
	// Only attempt the legacy full-Base64 form when no '@' appears before '?'/'#'.
	// Standard URIs with '@' must never fall back to legacy parsing, which would
	// strip query parameters (such as TLS/transport settings) and credentials.
	if parts, ok := peelLegacyShareLink(text); ok && !strings.ContainsRune(parts.encoded, '@') {
		if outbound, err := parseSocksLegacyLink(parts); err == nil {
			return outbound, nil
		}
	}
	return parseSocksStandardLink(text)
}

func parseSocksStandardLink(text string) (*conf.OutboundDetourConfig, error) {
	parsed, host, port, err := parseShareURIHostPort(text)
	if err != nil {
		return nil, err
	}
	username, password, err := parseUserPassUserInfo(parsed.URL.User, userInfoOptional)
	if err != nil {
		return nil, err
	}
	stream, err := streamSettingsFromParsedURI(parsed)
	if err != nil {
		return nil, err
	}
	return buildSocksOutbound(parsed.Fragment, host, port, username, password, stream)
}

func parseSocksLegacyLink(parts legacyShareParts) (*conf.OutboundDetourConfig, error) {
	decoded, err := decodeBase64Text(parts.encoded)
	if err != nil {
		return nil, err
	}
	creds, err := splitLegacyUserHostPort(decoded, userInfoOptional)
	if err != nil {
		return nil, err
	}
	return buildSocksOutbound(parts.fragment, creds.host, creds.port, creds.left, creds.right, nil)
}

func buildSocksOutbound(
	name, host string,
	port uint16,
	username, password string,
	stream *conf.StreamConfig,
) (*conf.OutboundDetourConfig, error) {
	return newShareOutbound("socks", name, &conf.SocksClientConfig{
		Address:  parseAddress(host),
		Port:     port,
		Username: username,
		Password: password,
	}, stream)
}
