package share

import (
	"fmt"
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
	parsed, err := parseShareURI(text)
	if err != nil {
		return nil, err
	}
	// Legacy socks://base64(user:pass@host:port) has no port in the outer URI;
	// let parseSocksLegacyLink handle it.
	if parsed.URL.Port() == "" {
		return nil, errInvalidShareURI
	}
	host := parsed.URL.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing socks host")
	}
	port, err := parseSharePort(parsed.URL.Port())
	if err != nil {
		return nil, err
	}

	var username, password string
	if parsed.URL.User != nil {
		if pass, ok := parsed.URL.User.Password(); ok {
			username = parsed.URL.User.Username()
			password = pass
		} else if raw := parsed.URL.User.Username(); raw != "" {
			if u, p, ok := strings.Cut(raw, ":"); ok {
				username = u
				password = p
			} else {
				decoded, err := decodeBase64Text(raw)
				if err != nil {
					return nil, err
				}
				u, p, ok := strings.Cut(decoded, ":")
				if !ok {
					return nil, fmt.Errorf("unsupported socks userinfo")
				}
				username = u
				password = p
			}
		}
	}

	var stream *conf.StreamConfig
	if parsed.HasQuery {
		stream, err = streamSettingsFromParsedURI(parsed)
		if err != nil {
			return nil, err
		}
	}
	return buildSocksOutbound(parsed.Fragment, host, port, username, password, stream)
}

func parseSocksLegacyLink(text string) (*conf.OutboundDetourConfig, error) {
	_, rest, found := strings.Cut(text, "://")
	if !found {
		return nil, errInvalidShareURI
	}
	body, fragment := splitShareFragment(rest)
	body = strings.TrimRight(strings.TrimSpace(body), "/")
	if body == "" {
		return nil, errInvalidShareURI
	}
	if !strings.ContainsRune(body, '@') {
		decoded, err := decodeBase64Text(body)
		if err != nil {
			return nil, err
		}
		body = decoded
	}

	at := strings.LastIndexByte(body, '@')
	if at <= 0 || at == len(body)-1 {
		return nil, errInvalidShareURI
	}
	userPart := body[:at]
	hostPort := body[at+1:]
	username, password, ok := strings.Cut(userPart, ":")
	if !ok {
		return nil, fmt.Errorf("unsupported legacy socks userinfo")
	}
	host, port, err := splitHostPortStrict(hostPort)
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
