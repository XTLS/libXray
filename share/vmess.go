package share

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// vmessFlexInt accepts JSON numbers or quoted numeric strings (and empty string
// as 0), matching v2rayN's JsonNumberHandling.AllowReadingFromString.
type vmessFlexInt int

func (v *vmessFlexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		*v = 0
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) {
		unquoted, err := strconv.Unquote(trimmed)
		if err != nil {
			return err
		}
		trimmed = strings.TrimSpace(unquoted)
		if trimmed == "" {
			*v = 0
			return nil
		}
	}
	parsed, err := strconv.Atoi(trimmed)
	if err != nil {
		return err
	}
	*v = vmessFlexInt(parsed)
	return nil
}

// vmessQRCode aligns with v2rayN's VmessQRCode DTO.
type vmessQRCode struct {
	V        vmessFlexInt    `json:"v,omitempty"`
	Ps       string          `json:"ps,omitempty"`
	Add      string          `json:"add,omitempty"`
	Port     vmessFlexInt    `json:"port,omitempty"`
	ID       string          `json:"id,omitempty"`
	Aid      vmessFlexInt    `json:"aid,omitempty"`
	Scy      string          `json:"scy,omitempty"`
	Net      string          `json:"net,omitempty"`
	Type     string          `json:"type,omitempty"`
	Host     string          `json:"host,omitempty"`
	Path     string          `json:"path,omitempty"`
	TLS      string          `json:"tls,omitempty"`
	SNI      string          `json:"sni,omitempty"`
	ALPN     string          `json:"alpn,omitempty"`
	FP       string          `json:"fp,omitempty"`
	Insecure string          `json:"insecure,omitempty"`
	VCN      string          `json:"vcn,omitempty"`
	PCS      string          `json:"pcs,omitempty"`
	ECH      string          `json:"ech,omitempty"`
	Extra    json.RawMessage `json:"extra,omitempty"`
	FM       json.RawMessage `json:"fm,omitempty"`
}

func parseVMessShareLink(text string) (*conf.OutboundDetourConfig, error) {
	body, _ := splitShareFragment(text)
	_, rest, found := strings.Cut(body, "://")
	if !found {
		return nil, errInvalidShareURI
	}
	// Align with v2rayN VmessFmt.Resolve: prefer standard XTLS #716 URI when '@'
	// is present, falling back to legacy Base64 JSON.
	if strings.ContainsRune(rest, '@') {
		if outbound, err := parseStdVMessLink(text); err == nil {
			return outbound, nil
		}
	}
	return parseLegacyVMessLink(text)
}

func parseStdVMessLink(text string) (*conf.OutboundDetourConfig, error) {
	parsed, err := parseShareURI(text)
	if err != nil {
		return nil, err
	}
	port, err := parseSharePort(parsed.URL.Port())
	if err != nil {
		return nil, err
	}
	host := parsed.URL.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing vmess host")
	}
	id := decodedUserInfo(parsed.URL)
	if id == "" {
		return nil, fmt.Errorf("missing vmess id")
	}

	outbound := &conf.OutboundDetourConfig{Protocol: "vmess"}
	setOutboundName(outbound, parsed.Fragment)

	settings := &conf.VMessOutboundConfig{
		Address:  parseAddress(host),
		Port:     port,
		ID:       id,
		Security: normalizeVMessSecurity(parsed.Query.Get("encryption"), false),
	}
	settingsRaw, err := marshalRawObjectOmitNull(settings)
	if err != nil {
		return nil, err
	}
	outbound.Settings = &settingsRaw

	streamSettings, err := streamSettingsFromParsedURI(parsed)
	if err != nil {
		return nil, err
	}
	outbound.StreamSetting = streamSettings
	return outbound, nil
}

func parseLegacyVMessLink(text string) (*conf.OutboundDetourConfig, error) {
	_, rest, found := strings.Cut(text, "://")
	if !found {
		return nil, errInvalidShareURI
	}
	body, fragment := splitShareFragment(rest)
	decoded, err := decodeBase64Text(strings.TrimSpace(body))
	if err != nil {
		return nil, err
	}

	var qr vmessQRCode
	if err := json.Unmarshal([]byte(stripUTF8BOM(decoded)), &qr); err != nil {
		return nil, err
	}
	if strings.TrimSpace(qr.Add) == "" || qr.Port < 1 || qr.Port > 65535 || strings.TrimSpace(qr.ID) == "" {
		return nil, fmt.Errorf("invalid legacy vmess link")
	}

	outbound := &conf.OutboundDetourConfig{Protocol: "vmess"}
	name := strings.TrimSpace(qr.Ps)
	if name == "" {
		name = fragment
	}
	setOutboundName(outbound, name)

	settings := &conf.VMessOutboundConfig{
		Address:  parseAddress(strings.TrimSpace(qr.Add)),
		Port:     uint16(qr.Port),
		ID:       strings.TrimSpace(qr.ID),
		Security: normalizeVMessSecurity(qr.Scy, true),
	}
	settingsRaw, err := marshalRawObjectOmitNull(settings)
	if err != nil {
		return nil, err
	}
	outbound.Settings = &settingsRaw

	streamSettings, err := buildVMessQRStream(qr)
	if err != nil {
		return nil, err
	}
	outbound.StreamSetting = streamSettings
	return outbound, nil
}

func buildVMessQRStream(qr vmessQRCode) (*conf.StreamConfig, error) {
	fields := transportFieldsFromVMessQR(qr)
	streamSettings, err := buildStreamFromTransportFields(fields)
	if err != nil {
		return nil, err
	}

	security := strings.ToLower(strings.TrimSpace(qr.TLS))
	if security == "" {
		security = "none"
	}
	streamSettings.Security = security

	if security == "tls" {
		tlsSettings := &conf.TLSConfig{
			Fingerprint:          normalizeFingerprint(qr.FP),
			ServerName:           strings.TrimSpace(qr.SNI),
			ECHConfigList:        strings.TrimSpace(qr.ECH),
			PinnedPeerCertSha256: strings.TrimSpace(qr.PCS),
			VerifyPeerCertByName: strings.TrimSpace(qr.VCN),
		}
		if alpn := strings.TrimSpace(qr.ALPN); alpn != "" {
			tlsSettings.ALPN = new(conf.StringList(strings.Split(alpn, ",")))
		}
		if tlsSettings.ServerName == "" {
			switch canonicalTransportName(fields.Network) {
			case "ws", "httpupgrade", "xhttp":
				if host := strings.TrimSpace(qr.Host); host != "" {
					tlsSettings.ServerName = host
				}
			}
			if tlsSettings.ServerName == "" {
				tlsSettings.ServerName = strings.TrimSpace(qr.Add)
			}
		}
		streamSettings.TLSSettings = tlsSettings
	}

	// Ensure transport network is valid for Xray-core.
	if _, err := streamSettings.Network.Build(); err != nil {
		return nil, err
	}
	return streamSettings, nil
}

func transportFieldsFromVMessQR(qr vmessQRCode) shareTransportFields {
	net := strings.ToLower(strings.TrimSpace(qr.Net))
	if net == "" {
		net = "raw"
	}
	fields := shareTransportFields{
		Network: net,
	}
	switch net {
	case "raw", "tcp":
		fields.HeaderType = strings.TrimSpace(qr.Type)
		fields.Host = qr.Host
		fields.Path = qr.Path
	case "kcp", "mkcp":
		fields.HeaderType = strings.TrimSpace(qr.Type)
	case "ws", "websocket", "httpupgrade":
		fields.Host = qr.Host
		fields.Path = qr.Path
	case "xhttp", "splithttp":
		fields.Host = qr.Host
		fields.Path = qr.Path
		if mode := strings.TrimSpace(qr.Type); !strings.EqualFold(mode, "none") {
			fields.XHTTPMode = mode
		}
		fields.ExtraJSON = rawJSONFieldToString(qr.Extra)
	case "grpc", "gun":
		fields.GrpcAuthority = qr.Host
		fields.GrpcServiceName = qr.Path
		mode := strings.ToLower(strings.TrimSpace(qr.Type))
		if mode == "none" {
			mode = ""
		}
		fields.GrpcMode = mode
	}
	fields.FMJSON = rawJSONFieldToString(qr.FM)
	return fields
}

func rawJSONFieldToString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		return ""
	}
	if strings.HasPrefix(trimmed, `"`) {
		if unquoted, err := strconv.Unquote(trimmed); err == nil {
			return strings.TrimSpace(unquoted)
		}
	}
	return trimmed
}

// normalizeVMessSecurity aligns with v2rayN's VmessSecurities fallback:
// valid ciphers ("aes-128-gcm", "chacha20-poly1305", "auto", "none", "zero")
// are normalized to lowercase; unknown ciphers fall back to "auto" so valid
// nodes with legacy cipher names are not dropped. When defaultAuto is false and
// raw is empty, empty string is preserved to match XTLS #716 round-trip shape.
func normalizeVMessSecurity(raw string, defaultAuto bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if defaultAuto {
			return "auto"
		}
		return ""
	}
	switch strings.ToLower(trimmed) {
	case "aes-128-gcm", "chacha20-poly1305", "auto", "none", "zero":
		return strings.ToLower(trimmed)
	default:
		return "auto"
	}
}
