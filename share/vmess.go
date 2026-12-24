package share

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// vmessTLSField tolerates string, boolean, and numeric JSON representations of
// the legacy VMess QR "tls" field (e.g. "tls", "", "none", "false", false, true, 0).
type vmessTLSField string

func (v *vmessTLSField) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	switch strings.ToLower(trimmed) {
	case "", "null", "false", "0":
		*v = ""
		return nil
	case "true", "1":
		*v = "tls"
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*v = vmessTLSField(s)
		return nil
	}
	// Ignore unexpected scalar types by falling back to plaintext.
	*v = ""
	return nil
}

// vmessQRCode carries the read fields of v2rayN's VmessQRCode DTO.
// Unread legacy metadata fields (v, aid, insecure) are intentionally omitted so
// non-string/non-integer values (e.g. "insecure": true, "v": "2.0") never fail
// JSON unmarshaling.
type vmessQRCode struct {
	Ps    string          `json:"ps,omitempty"`
	Add   string          `json:"add,omitempty"`
	Port  flexInt         `json:"port,omitempty"`
	ID    string          `json:"id,omitempty"`
	Scy   string          `json:"scy,omitempty"`
	Net   string          `json:"net,omitempty"`
	Type  string          `json:"type,omitempty"`
	Host  string          `json:"host,omitempty"`
	Path  string          `json:"path,omitempty"`
	TLS   vmessTLSField   `json:"tls,omitempty"`
	SNI   string          `json:"sni,omitempty"`
	ALPN  string          `json:"alpn,omitempty"`
	FP    string          `json:"fp,omitempty"`
	VCN   string          `json:"vcn,omitempty"`
	PCS   string          `json:"pcs,omitempty"`
	ECH   string          `json:"ech,omitempty"`
	Extra json.RawMessage `json:"extra,omitempty"`
	FM    json.RawMessage `json:"fm,omitempty"`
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

	// Align with v2rayN: only explicit "tls" enables TLS; empty, "none",
	// "false", "0", etc. remain plaintext.
	security := "none"
	if strings.EqualFold(strings.TrimSpace(string(qr.TLS)), "tls") {
		security = "tls"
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
			if canonical, ok := canonicalShareNetwork(fields.Network); ok {
				switch canonical {
				case "ws", "httpupgrade", "xhttp":
					if host := strings.TrimSpace(qr.Host); host != "" {
						tlsSettings.ServerName = host
					}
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
	rawNet := strings.ToLower(strings.TrimSpace(qr.Net))
	if rawNet == "" {
		rawNet = "raw"
	}
	net := rawNet
	if canonical, ok := canonicalShareNetwork(rawNet); ok {
		net = canonical
	}
	fields := shareTransportFields{
		Network: net,
	}
	switch net {
	case "raw":
		fields.HeaderType = strings.TrimSpace(qr.Type)
		fields.Host = qr.Host
		fields.Path = qr.Path
	case "ws", "httpupgrade":
		fields.Host = qr.Host
		fields.Path = qr.Path
	case "xhttp":
		fields.Host = qr.Host
		fields.Path = qr.Path
		if mode := strings.TrimSpace(qr.Type); !strings.EqualFold(mode, "none") {
			fields.XHTTPMode = mode
		}
		fields.ExtraJSON = rawJSONFieldToString(qr.Extra)
	case "grpc":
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
