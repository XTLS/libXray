package share

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

func parseShadowsocksShareLink(text string) (*conf.OutboundDetourConfig, error) {
	// Align with v2rayN ShadowsocksFmt.Resolve: try legacy full-Base64 first
	// when no '@' is outside Base64, otherwise SIP002.
	body, _ := splitShareFragment(text)
	_, rest, found := strings.Cut(body, "://")
	if !found {
		return nil, errInvalidShareURI
	}
	beforeQuery, _, _ := strings.Cut(rest, "?")
	if !strings.ContainsRune(beforeQuery, '@') {
		if outbound, err := parseShadowsocksLegacyLink(text); err == nil {
			return outbound, nil
		}
	}
	return parseShadowsocksSIP002Link(text)
}

func parseShadowsocksLegacyLink(text string) (*conf.OutboundDetourConfig, error) {
	_, rest, found := strings.Cut(text, "://")
	if !found {
		return nil, errInvalidShareURI
	}
	body, fragment := splitShareFragment(rest)
	encodedPart, rawQuery, hasQuery := strings.Cut(body, "?")
	encodedPart = strings.TrimRight(strings.TrimSpace(encodedPart), "/")
	if encodedPart == "" {
		return nil, errInvalidShareURI
	}
	decoded, err := decodeBase64Text(encodedPart)
	if err != nil {
		return nil, err
	}
	cipher, password, host, port, err := splitLegacyUserHostPort(decoded, true)
	if err != nil {
		return nil, err
	}

	var stream *conf.StreamConfig
	if hasQuery && rawQuery != "" {
		q := parseShareQuery(rawQuery)
		if q.Has("plugin") {
			stream, err = parseShadowsocksPlugin(q.GetRawDecoded("plugin"), host)
			if err != nil {
				return nil, err
			}
		}
	}
	return buildShadowsocksOutbound(fragment, host, port, cipher, password, stream)
}

func parseShadowsocksSIP002Link(text string) (*conf.OutboundDetourConfig, error) {
	parsed, err := parseShareURI(text)
	if err != nil {
		return nil, err
	}
	host := parsed.URL.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing shadowsocks host")
	}
	port, err := parseSharePort(parsed.URL.Port())
	if err != nil {
		return nil, err
	}
	cipher, password, err := parseUserPassUserInfo(parsed.URL.User, true)
	if err != nil {
		return nil, err
	}

	var stream *conf.StreamConfig
	if parsed.Query.Has("plugin") {
		stream, err = parseShadowsocksPlugin(parsed.Query.GetRawDecoded("plugin"), host)
		if err != nil {
			return nil, err
		}
	} else {
		stream, err = streamSettingsFromParsedURI(parsed)
		if err != nil {
			return nil, err
		}
	}
	return buildShadowsocksOutbound(parsed.Fragment, host, port, cipher, password, stream)
}

func buildShadowsocksOutbound(
	name, host string,
	port uint16,
	cipher, password string,
	stream *conf.StreamConfig,
) (*conf.OutboundDetourConfig, error) {
	if host == "" || port == 0 || cipher == "" || password == "" {
		return nil, fmt.Errorf("incomplete shadowsocks outbound")
	}
	outbound := &conf.OutboundDetourConfig{Protocol: "shadowsocks"}
	setOutboundName(outbound, name)

	settings := &conf.ShadowsocksClientConfig{
		Address:  parseAddress(host),
		Port:     port,
		Cipher:   cipher,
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

// parseShadowsocksPlugin translates v2rayN-supported SIP002/SIP003 plugins
// (obfs-local / simple-obfs HTTP obfuscation and v2ray-plugin WebSocket/TLS)
// into native Xray streamSettings.
func parseShadowsocksPlugin(pluginStr, fallbackHost string) (*conf.StreamConfig, error) {
	parts := splitSIP003Parts(pluginStr)
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty shadowsocks plugin")
	}

	pluginName := strings.TrimSpace(parts[0])
	if pluginName == "simple-obfs" {
		pluginName = "obfs-local"
	}

	switch pluginName {
	case "obfs-local":
		var obfsMode, obfsHost string
		for _, part := range parts[1:] {
			if val, ok := strings.CutPrefix(part, "obfs="); ok {
				obfsMode = val
			} else if val, ok := strings.CutPrefix(part, "obfs-host="); ok {
				obfsHost = val
			}
		}
		if obfsMode == "http" && obfsHost != "" {
			return buildStreamFromTransportFields(shareTransportFields{
				Network:    "raw",
				HeaderType: "http",
				Host:       obfsHost,
			})
		}
		return nil, nil

	case "v2ray-plugin":
		mode := "websocket"
		var host, path, muxStr string
		hasTLS := false
		for _, part := range parts[1:] {
			switch {
			case part == "tls":
				hasTLS = true
			case strings.HasPrefix(part, "mode="):
				mode = strings.TrimPrefix(part, "mode=")
			case strings.HasPrefix(part, "host="):
				host = strings.TrimPrefix(part, "host=")
			case strings.HasPrefix(part, "path="):
				path = unescapeSIP003Opt(strings.TrimPrefix(part, "path="))
			case strings.HasPrefix(part, "mux="):
				muxStr = strings.TrimPrefix(part, "mux=")
			}
		}
		if muxStr != "" {
			if muxCount, err := strconv.Atoi(muxStr); err == nil && muxCount > 0 {
				return nil, fmt.Errorf("unsupported v2ray-plugin mux=%d", muxCount)
			}
		}

		var stream *conf.StreamConfig
		if mode == "websocket" {
			var err error
			stream, err = buildStreamFromTransportFields(shareTransportFields{
				Network: "ws",
				Host:    host,
				Path:    path,
			})
			if err != nil {
				return nil, err
			}
		} else {
			stream = &conf.StreamConfig{Network: new(conf.TransportProtocol("raw"))}
		}
		if hasTLS {
			sni := host
			if sni == "" {
				sni = fallbackHost
			}
			stream.Security = "tls"
			stream.TLSSettings = &conf.TLSConfig{ServerName: sni}
		}
		return stream, nil

	default:
		// Align with v2rayN: unrecognized plugins do not abort base SS import.
		return nil, nil
	}
}

func splitSIP003Parts(s string) []string {
	var parts []string
	var cur strings.Builder
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte('\\')
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == ';' {
			if cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(c)
	}
	if escaped {
		cur.WriteByte('\\')
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func unescapeSIP003Opt(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next == '=' || next == ',' || next == '\\' || next == ';' {
				b.WriteByte(next)
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

type sip008Server struct {
	Remarks    string  `json:"remarks"`
	Server     string  `json:"server"`
	ServerPort flexInt `json:"server_port"`
	Method     string  `json:"method"`
	Password   string  `json:"password"`
	Plugin     string  `json:"plugin"`
	PluginOpts string  `json:"plugin_opts"`
}

func parseSIP008Servers(elements []json.RawMessage) ([]conf.OutboundDetourConfig, error) {
	outbounds := make([]conf.OutboundDetourConfig, 0, len(elements))
	for _, raw := range elements {
		var srv sip008Server
		if err := json.Unmarshal(raw, &srv); err != nil {
			continue
		}
		if strings.TrimSpace(srv.Server) == "" || srv.ServerPort < 1 || srv.ServerPort > 65535 ||
			strings.TrimSpace(srv.Method) == "" || srv.Password == "" {
			continue
		}
		var stream *conf.StreamConfig
		if plugin := strings.TrimSpace(srv.Plugin); plugin != "" {
			pluginSpec := plugin
			if opts := strings.TrimSpace(srv.PluginOpts); opts != "" {
				pluginSpec += ";" + opts
			}
			var err error
			stream, err = parseShadowsocksPlugin(pluginSpec, strings.TrimSpace(srv.Server))
			if err != nil {
				continue
			}
		}
		ob, err := buildShadowsocksOutbound(
			strings.TrimSpace(srv.Remarks),
			strings.TrimSpace(srv.Server),
			uint16(srv.ServerPort),
			strings.TrimSpace(srv.Method),
			srv.Password,
			stream,
		)
		if err == nil {
			outbounds = append(outbounds, *ob)
		}
	}
	if len(outbounds) == 0 {
		return nil, fmt.Errorf("no valid SIP008 servers found")
	}
	return outbounds, nil
}
