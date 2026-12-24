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
	if outbound, err := parseSocksStandardLink(text); err == nil {
		return outbound, nil
	}
	return parseSocksLegacyLink(text)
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

func parseSocksLegacyLink(text string) (*conf.OutboundDetourConfig, error) {
	_, rest, found := strings.Cut(text, "://")
	if !found {
		return nil, errInvalidShareURI
	}
	body, fragment := splitShareFragment(rest)
	encodedPart, _, _ := strings.Cut(body, "?")
	encodedPart = strings.TrimRight(strings.TrimSpace(encodedPart), "/")
	if encodedPart == "" {
		return nil, errInvalidShareURI
	}
	if !strings.ContainsRune(encodedPart, '@') {
		decoded, err := decodeBase64Text(encodedPart)
		if err != nil {
			return nil, err
		}
		encodedPart = decoded
	}

	username, password, host, port, err := splitLegacyUserHostPort(encodedPart, userInfoOptional)
	if err != nil {
		return nil, err
	}
	return buildSocksOutbound(fragment, host, port, username, password, nil)
}

func buildSocksOutbound(
	name, host string,
	port uint16,
	username, password string,
	stream *conf.StreamConfig,
) (*conf.OutboundDetourConfig, error) {
	outbound := &conf.OutboundDetourConfig{Protocol: "socks"}
	setOutboundName(outbound, name)

	settings := &conf.SocksClientConfig{
		Address:  parseAddress(host),
		Port:     port,
		Username: username,
		Password: password,
	}
	settingsRaw, err := marshalRawObjectOmitNull(settings)
	if err != nil {
		return nil, err
	}
	outbound.Settings = &settingsRaw
	outbound.StreamSetting = stream
	return outbound, nil
}
