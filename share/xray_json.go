package share

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/infra/conf"
)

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
