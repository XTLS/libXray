package share

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// normalizeJSONOutbound normalizes legacy Xray outbound JSON fields before
// conf.OutboundDetourConfig unmarshaling and Build() validation:
//   - flattens single-element settings.vnext[0] (vless, vmess) and
//     settings.servers[0] (trojan, shadowsocks, socks, http) to Xray v26 flat
//     settings; multi-element arrays are left untouched to fail Build();
//   - drops tlsSettings.allowInsecure so allowInsecure is never parsed;
//   - normalizes streamSettings network "gun" -> "grpc", fp "none" -> "",
//     padded/standard Base64 REALITY publicKey -> RawURLEncoding, and lifts
//     wsSettings/httpupgradeSettings headers.Host into host.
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
		normalizeJSONStreamSettings(stream)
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

func normalizeLegacyVnext(protocol string, settings map[string]any) {
	rawVnext, exists := settings["vnext"]
	if !exists {
		return
	}
	if rawVnext == nil {
		delete(settings, "vnext")
		return
	}
	vnext, ok := rawVnext.([]any)
	if !ok || len(vnext) != 1 {
		return
	}
	entry, ok := shareObject(vnext[0])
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
	rawServers, exists := settings["servers"]
	if !exists {
		return
	}
	if rawServers == nil {
		delete(settings, "servers")
		return
	}
	servers, ok := rawServers.([]any)
	if !ok || len(servers) != 1 {
		return
	}
	server, ok := shareObject(servers[0])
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
	rawServers, exists := settings["servers"]
	if !exists {
		return
	}
	if rawServers == nil {
		delete(settings, "servers")
		return
	}
	servers, ok := rawServers.([]any)
	if !ok || len(servers) != 1 {
		return
	}
	server, ok := shareObject(servers[0])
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
	switch v := value.(type) {
	case json.Number:
		parsed, err := strconv.ParseUint(strings.TrimSpace(v.String()), 10, 16)
		if err != nil || parsed == 0 {
			return 0, false
		}
		return uint16(parsed), true
	case float64:
		if v < 1 || v > 65535 || v != float64(uint16(v)) {
			return 0, false
		}
		return uint16(v), true
	case string:
		parsed, err := strconv.ParseUint(strings.TrimSpace(v), 10, 16)
		if err != nil || parsed == 0 {
			return 0, false
		}
		return uint16(parsed), true
	default:
		return 0, false
	}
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

func normalizeJSONStreamSettings(stream map[string]any) {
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
		if fp := shareString(tls["fingerprint"]); strings.EqualFold(strings.TrimSpace(fp), "none") {
			delete(tls, "fingerprint")
		}
	}

	if reality, ok := shareObject(stream["realitySettings"]); ok {
		if fp := shareString(reality["fingerprint"]); strings.EqualFold(strings.TrimSpace(fp), "none") {
			delete(reality, "fingerprint")
		}
		if pw := shareString(reality["password"]); pw != "" {
			reality["password"] = normalizeRealityPublicKey(pw)
		}
		if pk := shareString(reality["publicKey"]); pk != "" {
			reality["publicKey"] = normalizeRealityPublicKey(pk)
		}
	}

	for _, key := range []string{"wsSettings", "httpupgradeSettings"} {
		if transport, ok := shareObject(stream[key]); ok {
			liftTransportHeaderHost(transport)
		}
	}
}

func liftTransportHeaderHost(transport map[string]any) {
	if shareString(transport["host"]) != "" {
		return
	}
	headers, ok := shareObject(transport["headers"])
	if !ok {
		return
	}
	for k, v := range headers {
		if strings.EqualFold(k, "host") {
			if host := strings.TrimSpace(shareString(v)); host != "" {
				transport["host"] = host
				return
			}
		}
	}
}
