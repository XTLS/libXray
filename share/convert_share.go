package share

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// ConvertShareLinksToXrayJson parses share links, SIP008 JSON, wg-quick INI,
// Xray JSON outbounds, or an Age-encrypted subscription.
// The returned JSON contains only projected, buildable outbounds.
func ConvertShareLinksToXrayJson(links, secretKey string) (json.RawMessage, error) {
	text, encrypted, err := decryptShareText(links, secretKey)
	if err != nil {
		return nil, err
	}
	config, err := parseShareCandidates(text, true)
	if err != nil {
		if encrypted {
			return nil, ErrAgePlaintextUnsupported
		}
		return nil, err
	}
	config, err = filterBuildableOutbounds(config)
	if err == nil {
		var raw json.RawMessage
		raw, err = marshalShareConfigJSON(config)
		if err == nil {
			return raw, nil
		}
	}
	if encrypted {
		return nil, ErrAgePlaintextUnsupported
	}
	// Builder errors can contain credentials or whole source values.
	return nil, errors.New("no valid outbound found")
}

func parseShareCandidates(links string, allowBase64 bool) (*conf.Config, error) {
	text := strings.TrimSpace(stripUTF8BOM(FixWindowsReturn(links)))
	config := &conf.Config{}
	if strings.HasPrefix(text, "{") {
		var document struct {
			Outbounds []json.RawMessage `json:"outbounds"`
			Servers   []json.RawMessage `json:"servers"`
			Proxies   json.RawMessage   `json:"proxies"`
		}
		if err := json.Unmarshal([]byte(text), &document); err != nil {
			return nil, errors.New("invalid share JSON")
		}
		if document.Outbounds != nil {
			for _, raw := range document.Outbounds {
				normalized := normalizeJSONOutbound(raw)
				var outbound conf.OutboundDetourConfig
				if err := json.Unmarshal(normalized, &outbound); err == nil {
					config.OutboundConfigs = append(config.OutboundConfigs, outbound)
				}
			}
			return config, nil
		}
		if document.Proxies == nil && len(document.Servers) > 0 {
			if outbounds, err := parseSIP008Servers(document.Servers); err == nil && len(outbounds) > 0 {
				config.OutboundConfigs = append(config.OutboundConfigs, outbounds...)
				return config, nil
			}
		}
		return nil, errors.New("invalid share JSON outbounds")
	}
	if looksLikeWireGuardConfig(text) {
		if outbounds, err := parseWireGuardConfig(text); err == nil && len(outbounds) > 0 {
			config.OutboundConfigs = append(config.OutboundConfigs, outbounds...)
			return config, nil
		}
	}
	if strings.HasPrefix(text, "[") {
		var elements []json.RawMessage
		if err := json.Unmarshal([]byte(text), &elements); err != nil || len(elements) == 0 {
			return nil, errors.New("invalid share JSON array")
		}
		if outbounds, err := parseSIP008Servers(elements); err == nil && len(outbounds) > 0 {
			config.OutboundConfigs = append(config.OutboundConfigs, outbounds...)
			return config, nil
		}
		return nil, errors.New("unsupported share JSON array")
	}
	if hasShareSchemeLine(text) {
		for raw := range strings.SplitSeq(text, "\n") {
			line := strings.TrimSpace(stripUTF8BOM(raw))
			// Ignore subscription comments and text headers.
			scheme, _, found := strings.Cut(line, "://")
			if !found || strings.ContainsAny(scheme, " \t#") {
				continue
			}
			outbound, err := parseOutboundShareLink(line)
			if err == nil {
				config.OutboundConfigs = append(config.OutboundConfigs, *outbound)
			}
		}
		return config, nil
	}
	if allowBase64 {
		if decoded, err := decodeBase64Text(text); err == nil {
			return parseShareCandidates(decoded, false)
		}
	}
	return nil, errors.New("unsupported share format")
}
