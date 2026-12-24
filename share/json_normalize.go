package share

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// flexInt accepts JSON numbers or quoted numeric strings (and empty string as
// 0), matching v2rayN's JsonNumberHandling.AllowReadingFromString.
type flexInt int

func (v *flexInt) UnmarshalJSON(data []byte) error {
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
	*v = flexInt(parsed)
	return nil
}

// normalizeJSONOutbound normalizes legacy Xray outbound JSON fields before
// conf.OutboundDetourConfig unmarshaling and Build() validation:
//   - flattens single-element settings.vnext[0] (vless, vmess) and
//     settings.servers[0] (trojan, shadowsocks, socks, http) to Xray v26 flat
//     settings; multi-element arrays are left untouched to fail Build();
//   - drops tlsSettings.allowInsecure (including inside XHTTP downloadSettings)
//     so allowInsecure is never parsed;
//   - normalizes streamSettings network "gun" -> "grpc", fp "none" -> "",
//     padded/standard Base64 REALITY publicKey -> RawURLEncoding, xhttp mode
//     casing, and lifts & removes headers.Host on ws/httpupgrade/xhttp.
func normalizeJSONOutbound(raw json.RawMessage) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var outbound map[string]any
	if err := decoder.Decode(&outbound); err != nil || outbound == nil {
		return raw
	}

	protocol := strings.ToLower(shareString(outbound["protocol"]))
	if settings, ok := shareObject(outbound["settings"]); ok {
		normalizeLegacyOutboundSettings(protocol, settings)
	}
	if stream, ok := shareObject(outbound["streamSettings"]); ok {
		normalizeJSONStreamSettings(stream, 0)
	}

	encoded, err := json.Marshal(outbound)
	if err != nil {
		return raw
	}
	return encoded
}

func normalizeLegacyOutboundSettings(protocol string, settings map[string]any) {
	switch protocol {
	case "vless", "vmess":
		normalizeLegacyVnext(protocol, settings)
	case "trojan", "shadowsocks":
		normalizeLegacyFlatServers(protocol, settings)
	case "socks", "http":
		normalizeLegacyUserServers(settings)
	}
}

func extractSingleLegacyEntry(settings map[string]any, key string) (map[string]any, bool) {
	raw, exists := settings[key]
	if !exists {
		return nil, false
	}
	if raw == nil {
		delete(settings, key)
		return nil, false
	}
	items, ok := raw.([]any)
	if !ok || len(items) != 1 {
		return nil, false
	}
	return shareObject(items[0])
}

func normalizeLegacyVnext(protocol string, settings map[string]any) {
	entry, ok := extractSingleLegacyEntry(settings, "vnext")
	if !ok {
		return
	}
	users, ok := entry["users"].([]any)
	if !ok || len(users) != 1 {
		return
	}
	user, ok := shareObject(users[0])
	if !ok {
		return
	}
	// Do not silently merge conflicting flat and legacy fields.
	if hasNonEmptyField(settings, "address", "port", "id") {
		return
	}

	copyNormalizedHostPort(settings, entry)
	if protocol == "vless" {
		copyNormalizedFields(settings, user,
			"id", "flow", "seed", "encryption", "level", "email", "reverse", "testpre", "testseed",
		)
	} else {
		copyNormalizedFields(settings, user,
			"id", "security", "level", "email", "experiments",
		)
	}
	delete(settings, "vnext")
}

func normalizeLegacyFlatServers(protocol string, settings map[string]any) {
	server, ok := extractSingleLegacyEntry(settings, "servers")
	if !ok {
		return
	}
	if hasNonEmptyField(settings, "address", "port", "password", "method") {
		return
	}

	copyNormalizedHostPort(settings, server)
	if protocol == "shadowsocks" {
		copyNormalizedFields(settings, server, "method", "password", "email", "level")
	} else {
		copyNormalizedFields(settings, server, "password", "email", "level")
	}
	delete(settings, "servers")
}

func normalizeLegacyUserServers(settings map[string]any) {
	server, ok := extractSingleLegacyEntry(settings, "servers")
	if !ok {
		return
	}
	if hasNonEmptyField(settings, "address", "port", "user", "pass") {
		return
	}

	var singleUser map[string]any
	if rawUsers, hasUsers := server["users"]; hasUsers && rawUsers != nil {
		users, ok := rawUsers.([]any)
		if !ok || len(users) > 1 {
			return
		}
		if len(users) == 1 {
			user, ok := shareObject(users[0])
			if !ok {
				return
			}
			singleUser = user
		}
	}

	copyNormalizedHostPort(settings, server)
	if singleUser != nil {
		copyNormalizedFields(settings, singleUser, "user", "pass", "level", "email")
	}
	delete(settings, "servers")
}

func copyNormalizedHostPort(target, source map[string]any) {
	if addr, ok := source["address"]; ok && addr != nil {
		target["address"] = addr
	}
	if rawPort, ok := source["port"]; ok && rawPort != nil {
		if port, ok := parseJSONPort(rawPort); ok {
			target["port"] = port
		} else {
			target["port"] = rawPort
		}
	}
}

func parseJSONPort(value any) (uint16, bool) {
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = v
	default:
		return 0, false
	}
	port, err := parseSharePort(text)
	if err != nil {
		return 0, false
	}
	return port, true
}

func copyNormalizedFields(target, source map[string]any, fields ...string) {
	for _, field := range fields {
		if value, ok := source[field]; ok && value != nil {
			target[field] = value
		}
	}
}

func hasNonEmptyField(object map[string]any, fields ...string) bool {
	for _, field := range fields {
		if value, ok := object[field]; ok && !emptyShareValue(value) {
			return true
		}
	}
	return false
}

func normalizeJSONStreamSettings(stream map[string]any, depth int) {
	if depth > 2 {
		return
	}
	for _, key := range []string{"network", "method"} {
		if strings.EqualFold(shareString(stream[key]), "gun") {
			stream[key] = "grpc"
		}
	}
	if sec := shareString(stream["security"]); sec != "" {
		stream["security"] = strings.ToLower(strings.TrimSpace(sec))
	}

	if tls, ok := shareObject(stream["tlsSettings"]); ok {
		for key := range tls {
			if strings.EqualFold(key, "allowInsecure") {
				delete(tls, key)
			}
		}
		normalizeFingerprintField(tls)
	}

	if reality, ok := shareObject(stream["realitySettings"]); ok {
		normalizeFingerprintField(reality)
		if pw := shareString(reality["password"]); pw != "" {
			reality["password"] = normalizeRealityPublicKey(pw)
		}
		if pk := shareString(reality["publicKey"]); pk != "" {
			reality["publicKey"] = normalizeRealityPublicKey(pk)
		}
	}

	for _, key := range []string{"wsSettings", "httpupgradeSettings"} {
		if transport, ok := shareObject(stream[key]); ok {
			liftAndStripTransportHeaderHost(transport)
		}
	}
	for _, key := range []string{"xhttpSettings", "splithttpSettings"} {
		if xhttp, ok := shareObject(stream[key]); ok {
			normalizeJSONXHTTPSettings(xhttp, depth)
		}
	}
}

func normalizeJSONXHTTPSettings(xhttp map[string]any, depth int) {
	if depth > 2 {
		return
	}
	if mode := strings.TrimSpace(shareString(xhttp["mode"])); mode != "" {
		xhttp["mode"] = strings.ToLower(mode)
	}
	liftAndStripTransportHeaderHost(xhttp)
	if dl, ok := shareObject(xhttp["downloadSettings"]); ok {
		normalizeJSONStreamSettings(dl, depth+1)
	}
	if extra, ok := shareObject(xhttp["extra"]); ok {
		normalizeJSONXHTTPSettings(extra, depth+1)
	}
}

func normalizeFingerprintField(target map[string]any) {
	if fp := normalizeFingerprint(shareString(target["fingerprint"])); fp == "" {
		delete(target, "fingerprint")
	} else {
		target["fingerprint"] = fp
	}
}

func extractHeaderHost(transport map[string]any) string {
	headers, ok := shareObject(transport["headers"])
	if !ok {
		return ""
	}
	for k, v := range headers {
		if strings.EqualFold(k, "host") {
			if host := strings.TrimSpace(shareString(v)); host != "" {
				return host
			}
		}
	}
	return ""
}

// liftAndStripTransportHeaderHost copies headers["Host"] into transport["host"]
// when host is empty, and always removes case-insensitive "host" keys from
// headers so Xray-core v26 httpupgrade/xhttp builders do not reject the node.
func liftAndStripTransportHeaderHost(transport map[string]any) {
	headers, ok := shareObject(transport["headers"])
	if !ok {
		return
	}
	if shareString(transport["host"]) == "" {
		if host := extractHeaderHost(transport); host != "" {
			transport["host"] = host
		}
	}
	for k := range headers {
		if strings.EqualFold(k, "host") {
			delete(headers, k)
		}
	}
	if len(headers) == 0 {
		delete(transport, "headers")
	}
}
