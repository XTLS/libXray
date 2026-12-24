package share

import (
	"bytes"
	"encoding/json"
	"strings"
)

// normalizeJSONOutbound normalizes legacy Xray outbound JSON fields before
// conf.OutboundDetourConfig unmarshaling and Build() validation:
//   - flattens single-element settings.vnext[0] (vless, vmess) and
//     settings.servers[0] (trojan, shadowsocks, socks, http) to Xray v26 flat
//     settings; multi-element arrays are left untouched to fail Build();
//   - drops tlsSettings.allowInsecure (including inside XHTTP downloadSettings)
//     so allowInsecure is never parsed;
//   - normalizes streamSettings network "gun" -> "grpc", fp "none" -> "",
//     padded/standard Base64 REALITY publicKey -> RawURLEncoding, xhttp mode
//     casing, and lifts & removes headers.Host on ws/httpupgrade/xhttp (lifting
//     extra.headers.Host into the outer xhttp host because Xray-core overwrites
//     extra.Host with outer host).
//
// Container keys are matched case-insensitively to align with Go's encoding/json.
func normalizeJSONOutbound(raw json.RawMessage) json.RawMessage {
	outbound, ok := decodeJSONObjectWithNumbers(raw)
	if !ok {
		return raw
	}

	protocol := strings.ToLower(lookupStringFold(outbound, "protocol"))
	if _, settings, ok := lookupObjectFold(outbound, "settings"); ok {
		normalizeLegacyOutboundSettings(protocol, settings)
	}
	if _, stream, ok := lookupObjectFold(outbound, "streamSettings"); ok {
		normalizeJSONStreamSettings(stream, 0)
	}

	encoded, err := json.Marshal(outbound)
	if err != nil {
		return raw
	}
	return encoded
}

// normalizeJSONXHTTPExtra normalizes legacy incompatibilities inside a raw
// XHTTP extra JSON object (used by share-URI parsers as well as Xray JSON).
// Returns the normalized JSON (unchanged byte-for-byte if no modifications
// occurred) and any Host value lifted from extra.headers["Host"] so the caller
// can assign it to the outer xhttpSettings.host.
func normalizeJSONXHTTPExtra(raw json.RawMessage) (json.RawMessage, string) {
	extra, ok := decodeJSONObjectWithNumbers(raw)
	if !ok {
		return raw, ""
	}
	liftedHost, changed := normalizeJSONXHTTPExtraObject(extra, 0)
	if !changed {
		return raw, liftedHost
	}
	encoded, err := json.Marshal(extra)
	if err != nil {
		return raw, liftedHost
	}
	return encoded, liftedHost
}

func decodeJSONObjectWithNumbers(raw json.RawMessage) (map[string]any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, false
	}
	return object, true
}

func lookupKeyFold(object map[string]any, target string) (string, any, bool) {
	if val, ok := object[target]; ok {
		return target, val, true
	}
	for k, v := range object {
		if strings.EqualFold(k, target) {
			return k, v, true
		}
	}
	return "", nil, false
}

func lookupObjectFold(object map[string]any, target string) (string, map[string]any, bool) {
	key, val, ok := lookupKeyFold(object, target)
	if !ok {
		return "", nil, false
	}
	child, ok := shareObject(val)
	if !ok {
		return "", nil, false
	}
	return key, child, true
}

func lookupStringFold(object map[string]any, target string) string {
	_, val, ok := lookupKeyFold(object, target)
	if !ok {
		return ""
	}
	return shareString(val)
}

func deleteKeysFold(object map[string]any, target string) bool {
	deleted := false
	for k := range object {
		if strings.EqualFold(k, target) {
			delete(object, k)
			deleted = true
		}
	}
	return deleted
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

func extractSingleLegacyEntry(settings map[string]any, key string) (string, map[string]any, bool) {
	actualKey, raw, exists := lookupKeyFold(settings, key)
	if !exists {
		return "", nil, false
	}
	if raw == nil {
		delete(settings, actualKey)
		return "", nil, false
	}
	items, ok := raw.([]any)
	if !ok || len(items) != 1 {
		return "", nil, false
	}
	entry, ok := shareObject(items[0])
	if !ok {
		return "", nil, false
	}
	return actualKey, entry, true
}

func normalizeLegacyVnext(protocol string, settings map[string]any) {
	actualKey, entry, ok := extractSingleLegacyEntry(settings, "vnext")
	if !ok {
		return
	}
	_, rawUsers, hasUsers := lookupKeyFold(entry, "users")
	users, ok := rawUsers.([]any)
	if !hasUsers || !ok || len(users) != 1 {
		return
	}
	user, ok := shareObject(users[0])
	if !ok {
		return
	}
	// Do not silently merge conflicting flat and legacy fields.
	if hasNonEmptyFieldFold(settings, "address", "port", "id") {
		return
	}

	copyNormalizedHostPort(settings, entry)
	if protocol == "vless" {
		copyNormalizedFieldsFold(settings, user,
			"id", "flow", "seed", "encryption", "level", "email", "reverse", "testpre", "testseed",
		)
	} else {
		copyNormalizedFieldsFold(settings, user,
			"id", "security", "level", "email", "experiments",
		)
	}
	delete(settings, actualKey)
}

func normalizeLegacyFlatServers(protocol string, settings map[string]any) {
	actualKey, server, ok := extractSingleLegacyEntry(settings, "servers")
	if !ok {
		return
	}
	if hasNonEmptyFieldFold(settings, "address", "port", "password", "method") {
		return
	}

	copyNormalizedHostPort(settings, server)
	if protocol == "shadowsocks" {
		copyNormalizedFieldsFold(settings, server, "method", "password", "email", "level")
	} else {
		copyNormalizedFieldsFold(settings, server, "password", "email", "level")
	}
	delete(settings, actualKey)
}

func normalizeLegacyUserServers(settings map[string]any) {
	actualKey, server, ok := extractSingleLegacyEntry(settings, "servers")
	if !ok {
		return
	}
	if hasNonEmptyFieldFold(settings, "address", "port", "user", "pass") {
		return
	}

	var singleUser map[string]any
	if _, rawUsers, hasUsers := lookupKeyFold(server, "users"); hasUsers && rawUsers != nil {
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
		copyNormalizedFieldsFold(settings, singleUser, "user", "pass", "level", "email")
	}
	delete(settings, actualKey)
}

func copyNormalizedHostPort(target, source map[string]any) {
	if _, addr, ok := lookupKeyFold(source, "address"); ok && addr != nil {
		target["address"] = addr
	}
	if _, rawPort, ok := lookupKeyFold(source, "port"); ok && rawPort != nil {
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

func copyNormalizedFieldsFold(target, source map[string]any, fields ...string) {
	for _, field := range fields {
		if _, value, ok := lookupKeyFold(source, field); ok && value != nil {
			target[field] = value
		}
	}
}

func hasNonEmptyFieldFold(object map[string]any, fields ...string) bool {
	for _, field := range fields {
		if _, value, ok := lookupKeyFold(object, field); ok && !emptyShareValue(value) {
			return true
		}
	}
	return false
}

func normalizeJSONStreamSettings(stream map[string]any, depth int) bool {
	if depth > 2 {
		return false
	}
	changed := false
	for _, key := range []string{"network", "method"} {
		if actualKey, val, ok := lookupKeyFold(stream, key); ok && strings.EqualFold(shareString(val), "gun") {
			stream[actualKey] = "grpc"
			changed = true
		}
	}
	if secKey, val, ok := lookupKeyFold(stream, "security"); ok {
		if sec := shareString(val); sec != "" {
			normalized := strings.ToLower(strings.TrimSpace(sec))
			if normalized != sec {
				stream[secKey] = normalized
				changed = true
			}
		}
	}

	if _, tls, ok := lookupObjectFold(stream, "tlsSettings"); ok {
		if deleteKeysFold(tls, "allowInsecure") {
			changed = true
		}
		if normalizeFingerprintField(tls) {
			changed = true
		}
	}

	if _, reality, ok := lookupObjectFold(stream, "realitySettings"); ok {
		if normalizeFingerprintField(reality) {
			changed = true
		}
		for _, field := range []string{"password", "publicKey"} {
			if actualKey, val, ok := lookupKeyFold(reality, field); ok {
				if raw := shareString(val); raw != "" {
					if norm := normalizeRealityPublicKey(raw); norm != raw {
						reality[actualKey] = norm
						changed = true
					}
				}
			}
		}
	}

	for _, key := range []string{"wsSettings", "httpupgradeSettings"} {
		if _, transport, ok := lookupObjectFold(stream, key); ok {
			if liftAndStripTransportHeaderHost(transport) {
				changed = true
			}
		}
	}
	for _, key := range []string{"xhttpSettings", "splithttpSettings"} {
		if _, xhttp, ok := lookupObjectFold(stream, key); ok {
			if normalizeJSONXHTTPSettings(xhttp, depth) {
				changed = true
			}
		}
	}
	return changed
}

func normalizeJSONXHTTPSettings(xhttp map[string]any, depth int) bool {
	if depth > 2 {
		return false
	}
	changed := false
	if modeKey, val, ok := lookupKeyFold(xhttp, "mode"); ok {
		if mode := shareString(val); mode != "" {
			norm := strings.ToLower(strings.TrimSpace(mode))
			if norm != mode {
				xhttp[modeKey] = norm
				changed = true
			}
		}
	}
	if liftAndStripTransportHeaderHost(xhttp) {
		changed = true
	}
	if _, dl, ok := lookupObjectFold(xhttp, "downloadSettings"); ok {
		if normalizeJSONStreamSettings(dl, depth+1) {
			changed = true
		}
	}
	if _, extra, ok := lookupObjectFold(xhttp, "extra"); ok {
		liftedHost, extraChanged := normalizeJSONXHTTPExtraObject(extra, depth+1)
		if extraChanged {
			changed = true
		}
		// Xray-core SplitHTTPConfig.Build overwrites extra.Host with outer c.Host,
		// so any host lifted from extra.headers["Host"] must land on outer host.
		if liftedHost != "" && lookupStringFold(xhttp, "host") == "" {
			xhttp["host"] = liftedHost
			changed = true
		}
	}
	return changed
}

// normalizeJSONXHTTPExtraObject strips headers.Host (returning any lifted host
// for the outer xhttpSettings.host without inserting a dead extra.host key) and
// normalizes nested downloadSettings.
func normalizeJSONXHTTPExtraObject(extra map[string]any, depth int) (string, bool) {
	if depth > 2 {
		return "", false
	}
	changed := false
	liftedHost, stripped := stripTransportHeaderHost(extra)
	if stripped {
		changed = true
	}
	if _, dl, ok := lookupObjectFold(extra, "downloadSettings"); ok {
		if normalizeJSONStreamSettings(dl, depth+1) {
			changed = true
		}
	}
	if _, nestedExtra, ok := lookupObjectFold(extra, "extra"); ok {
		nestedHost, nestedChanged := normalizeJSONXHTTPExtraObject(nestedExtra, depth+1)
		if nestedChanged {
			changed = true
		}
		if liftedHost == "" {
			liftedHost = nestedHost
		}
	}
	return liftedHost, changed
}

func normalizeFingerprintField(target map[string]any) bool {
	key, val, ok := lookupKeyFold(target, "fingerprint")
	if !ok {
		return false
	}
	raw := shareString(val)
	if fp := normalizeFingerprint(raw); fp == "" {
		delete(target, key)
		return true
	} else if fp != raw {
		target[key] = fp
		return true
	}
	return false
}

func extractHeaderHost(transport map[string]any) string {
	_, headers, ok := lookupObjectFold(transport, "headers")
	if !ok {
		return ""
	}
	return strings.TrimSpace(lookupStringFold(headers, "host"))
}

// stripTransportHeaderHost removes case-insensitive "host" keys from
// transport["headers"] (and deletes headers if emptied) and returns the first
// non-empty Host value found.
func stripTransportHeaderHost(transport map[string]any) (string, bool) {
	headersKey, headers, ok := lookupObjectFold(transport, "headers")
	if !ok {
		return "", false
	}
	host := strings.TrimSpace(lookupStringFold(headers, "host"))
	if !deleteKeysFold(headers, "host") {
		return host, false
	}
	if len(headers) == 0 {
		delete(transport, headersKey)
	}
	return host, true
}

// liftAndStripTransportHeaderHost copies headers["Host"] into transport["host"]
// when host is empty, and always removes case-insensitive "host" keys from
// headers so Xray-core v26 httpupgrade/xhttp builders do not reject the node.
func liftAndStripTransportHeaderHost(transport map[string]any) bool {
	host, stripped := stripTransportHeaderHost(transport)
	changed := stripped
	if host != "" && lookupStringFold(transport, "host") == "" {
		transport["host"] = host
		changed = true
	}
	return changed
}
