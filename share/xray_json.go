package share

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/infra/conf"
)

// unquoteJSONString decodes a JSON string token according to RFC 8259 (unlike
// strconv.Unquote, it accepts valid JSON escapes such as \/ and UTF-16
// surrogate pairs).
func unquoteJSONString(data []byte) (string, bool) {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return "", false
	}
	return s, true
}

// flexInt accepts JSON numbers or quoted numeric strings (and empty string as
// 0), matching v2rayN's JsonNumberHandling.AllowReadingFromString.
type flexInt int

func (v *flexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*v = 0
		return nil
	}
	if unquoted, ok := unquoteJSONString(data); ok {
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
	*v = flexInt(parsed)
	return nil
}

type XrayRawSettingsHeader struct {
	Type    string                        `json:"type,omitempty"`
	Request *XrayRawSettingsHeaderRequest `json:"request,omitempty"`
}

type XrayRawSettingsHeaderRequest struct {
	Path    []string                             `json:"path,omitempty"`
	Headers *XrayRawSettingsHeaderRequestHeaders `json:"headers,omitempty"`
}

type XrayRawSettingsHeaderRequestHeaders struct {
	Host []string `json:"Host,omitempty"`
}

func setOutboundName(outbound *conf.OutboundDetourConfig, name string) {
	outbound.Tag = name
}

func getOutboundName(outbound conf.OutboundDetourConfig) string {
	if len(outbound.Tag) > 0 {
		return outbound.Tag
	}
	if len(outbound.Protocol) > 0 {
		return outbound.Protocol
	}
	return ""
}

func parseAddress(addr string) conf.Address {
	return conf.Address{Address: net.ParseAddress(addr)}
}

func isMissingAddress(address conf.Address) bool {
	return address.Address == nil || strings.TrimSpace(address.String()) == ""
}

func newShareOutbound(
	protocol, name string,
	settings any,
	stream *conf.StreamConfig,
) (*conf.OutboundDetourConfig, error) {
	settingsRaw, err := marshalRawObjectOmitNull(settings)
	if err != nil {
		return nil, err
	}
	outbound := &conf.OutboundDetourConfig{
		Protocol:      protocol,
		Settings:      &settingsRaw,
		StreamSetting: stream,
	}
	setOutboundName(outbound, name)
	return outbound, nil
}

// marshalRawObjectOmitNull marshals v to JSON and drops top-level null keys
// from object payloads so Xray-core's non-omitempty legacy fields (such as
// LegacyVnext / LegacyServers) do not emit explicit nulls that fail Build.
func marshalRawObjectOmitNull(v any) (json.RawMessage, error) {
	vBytes, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(vBytes, &fields); err != nil {
		return json.RawMessage(vBytes), nil
	}
	for key, raw := range fields {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			delete(fields, key)
		}
	}
	cleaned, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(cleaned), nil
}
