package share

import (
	"encoding/base64"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// normalizeFingerprint normalizes common client sentinel values like "none" to
// empty string so Xray-core does not reject them as unknown fingerprints.
func normalizeFingerprint(fp string) string {
	fp = strings.TrimSpace(fp)
	if strings.EqualFold(fp, "none") {
		return ""
	}
	return fp
}

// normalizeRealityPublicKey normalizes standard or padded Base64 32-byte keys
// to Xray-core's required RawURLEncoding. Invalid values are returned unchanged
// so Xray-core's builder still rejects malformed keys.
func normalizeRealityPublicKey(pbk string) string {
	pbk = strings.TrimSpace(pbk)
	if pbk == "" {
		return ""
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(pbk); err == nil && len(decoded) == 32 {
		return pbk
	}
	normalized := strings.TrimRight(pbk, "=")
	normalized = strings.NewReplacer("+", "-", "/", "_").Replace(normalized)
	if decoded, err := base64.RawURLEncoding.DecodeString(normalized); err == nil && len(decoded) == 32 {
		return base64.RawURLEncoding.EncodeToString(decoded)
	}
	return pbk
}

func streamSettingsFromParsedURI(parsed *parsedShareURI) (*conf.StreamConfig, error) {
	if parsed.Query.Len() == 0 && parsed.Scheme != "trojan" {
		return nil, nil
	}

	fields := transportFieldsFromShareQuery(parsed.Query)
	streamSettings, err := buildStreamFromTransportFields(fields)
	if err != nil {
		return nil, err
	}

	if err := parseSecurityFromParsedURI(parsed, streamSettings); err != nil {
		return nil, err
	}
	return streamSettings, nil
}

func parseSecurityFromParsedURI(parsed *parsedShareURI, streamSettings *conf.StreamConfig) error {
	query := parsed.Query

	tlsSettings := &conf.TLSConfig{}
	realitySettings := &conf.REALITYConfig{}

	fp := normalizeFingerprint(query.Get("fp"))
	tlsSettings.Fingerprint = fp
	realitySettings.Fingerprint = fp

	sni := strings.TrimSpace(query.Get("sni"))
	if sni == "" {
		sni = strings.TrimSpace(query.Get("peer"))
	}
	if sni == "" && (parsed.Scheme == "vmess" || parsed.Scheme == "vless") {
		sni = parsed.URL.Hostname()
	}
	tlsSettings.ServerName = sni
	realitySettings.ServerName = sni

	tlsSettings.ECHConfigList = strings.TrimSpace(query.GetPercentDecoded("ech"))
	tlsSettings.PinnedPeerCertSha256 = strings.TrimSpace(query.GetPercentDecoded("pcs"))
	tlsSettings.VerifyPeerCertByName = strings.TrimSpace(query.GetPercentDecoded("vcn"))

	if alpn := strings.TrimSpace(query.Get("alpn")); alpn != "" {
		tlsSettings.ALPN = new(conf.StringList(strings.Split(alpn, ",")))
	}

	pbk := normalizeRealityPublicKey(query.GetPercentDecoded("pbk"))
	realitySettings.Password = pbk
	realitySettings.PublicKey = pbk
	realitySettings.ShortId = strings.TrimSpace(query.Get("sid"))
	realitySettings.Mldsa65Verify = strings.TrimSpace(query.GetPercentDecoded("pqv"))
	realitySettings.SpiderX = query.Get("spx")

	security := strings.ToLower(strings.TrimSpace(query.Get("security")))
	if security == "" {
		streamSettings.Security = "none"
	} else {
		streamSettings.Security = security
	}

	switch parsed.Scheme {
	case "trojan", "hysteria2", "hy2":
		if streamSettings.Security == "none" {
			streamSettings.Security = "tls"
		}
	}

	network, err := streamSettings.Network.Build()
	if err != nil {
		return err
	}
	if network == "websocket" && tlsSettings.ServerName == "" &&
		streamSettings.WSSettings != nil && streamSettings.WSSettings.Host != "" {
		tlsSettings.ServerName = streamSettings.WSSettings.Host
	}

	switch streamSettings.Security {
	case "tls":
		streamSettings.TLSSettings = tlsSettings
	case "reality":
		streamSettings.REALITYSettings = realitySettings
	}
	return nil
}
