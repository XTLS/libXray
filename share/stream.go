package share

import (
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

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

	tlsSettings.ECHConfigList = strings.TrimSpace(query.GetRawDecoded("ech"))
	tlsSettings.PinnedPeerCertSha256 = strings.TrimSpace(query.GetRawDecoded("pcs"))
	tlsSettings.VerifyPeerCertByName = strings.TrimSpace(query.GetRawDecoded("vcn"))

	if alpn := strings.TrimSpace(query.Get("alpn")); alpn != "" {
		tlsSettings.ALPN = new(conf.StringList(strings.Split(alpn, ",")))
	}

	pbk := normalizeRealityPublicKey(query.GetRawDecoded("pbk"))
	realitySettings.Password = pbk
	realitySettings.PublicKey = pbk
	realitySettings.ShortId = strings.TrimSpace(query.Get("sid"))
	realitySettings.Mldsa65Verify = strings.TrimSpace(query.GetRawDecoded("pqv"))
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
