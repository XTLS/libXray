package share

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

var errHysteria2Link = errors.New("unsupported or invalid Hysteria2 share link")

// Hysteria permits port lists in the authority, which net/url rejects. Replace
// only that port component before parsing; split fragment and query first so
// unescaped characters in remarks or query parameters never break parsing.
func hysteria2URL(text string) (*parsedShareURI, conf.PortList, error) {
	mainPart, fragment := splitShareFragment(text)
	scheme, rest, found := strings.Cut(mainPart, "://")
	if !found {
		return nil, conf.PortList{}, errHysteria2Link
	}
	lowerScheme := strings.ToLower(scheme)

	authorityAndPath, rawQuery, hasQuery := strings.Cut(rest, "?")
	authorityAndPath = escapeUserInfoSlash(authorityAndPath)
	pathEnd := strings.IndexByte(authorityAndPath, '/')
	authority, pathSuffix := authorityAndPath, ""
	if pathEnd >= 0 {
		authority, pathSuffix = authorityAndPath[:pathEnd], authorityAndPath[pathEnd:]
	}
	user, hostPort := "", authority
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, hostPort = authority[:at+1], authority[at+1:]
	}
	host, portText := hostPort, "443"
	if strings.HasPrefix(hostPort, "[") {
		closeIdx := strings.IndexByte(hostPort, ']')
		if closeIdx < 0 {
			return nil, conf.PortList{}, errHysteria2Link
		}
		host = hostPort[:closeIdx+1]
		if net.ParseIP(host[1:len(host)-1]) == nil {
			return nil, conf.PortList{}, errHysteria2Link
		}
		if tail := hostPort[closeIdx+1:]; tail != "" {
			if !strings.HasPrefix(tail, ":") {
				return nil, conf.PortList{}, errHysteria2Link
			}
			portText = tail[1:]
		}
	} else if strings.Contains(hostPort, ":") {
		host, portText, _ = strings.Cut(hostPort, ":")
	}
	ports, err := hysteria2Ports(portText)
	if err != nil {
		return nil, conf.PortList{}, err
	}
	baseURI := lowerScheme + "://" + user + host + ":" + strconv.Itoa(int(ports.Range[0].From)) + pathSuffix
	link, err := url.Parse(baseURI)
	if err != nil {
		sanitized := escapeStrayPercent(baseURI)
		if sanitized != baseURI {
			link, err = url.Parse(sanitized)
		}
	}
	if err != nil || link.Hostname() == "" || (link.Path != "" && link.Path != "/") {
		return nil, conf.PortList{}, errHysteria2Link
	}
	link.Fragment = fragment
	link.RawQuery = rawQuery

	return &parsedShareURI{
		Scheme:   lowerScheme,
		URL:      link,
		Query:    parseShareQuery(rawQuery),
		Fragment: fragment,
		HasQuery: hasQuery && rawQuery != "",
	}, ports, nil
}

func hysteria2Ports(text string) (conf.PortList, error) {
	ports := conf.PortList{}
	for item := range strings.SplitSeq(text, ",") {
		from, to, ranged := strings.Cut(item, "-")
		if !ranged {
			to = from
		}
		left, leftErr := strconv.ParseUint(from, 10, 16)
		right, rightErr := strconv.ParseUint(to, 10, 16)
		if leftErr != nil || rightErr != nil || left == 0 || left > right {
			return conf.PortList{}, errHysteria2Link
		}
		ports.Range = append(ports.Range, conf.PortRange{From: uint32(left), To: uint32(right)})
	}
	return ports, nil
}

func parseHysteria2Link(text string) (*conf.OutboundDetourConfig, error) {
	parsed, ports, err := hysteria2URL(text)
	if err != nil {
		return nil, err
	}
	query := parsed.Query

	// Align with vless/trojan: ignore insecure/allowInsecure (keep strict TLS
	// verification enabled) and tolerate duplicate query parameters (first wins).
	// Retain rejection of pinSHA256 because Hysteria leaf pinning is not
	// equivalent to Xray's pcs chain hash.
	security := strings.ToLower(strings.TrimSpace(query.Get("security")))
	if query.GetRawDecoded("pinSHA256") != "" || (security != "" && security != "tls") {
		return nil, errHysteria2Link
	}
	// Preserve old port-query links, while exporting standard multi-port authorities.
	for _, key := range []string{"ports", "mport"} {
		if query.Has(key) {
			if len(ports.Range) != 1 || ports.Range[0].From != ports.Range[0].To || (key == "mport" && query.Has("ports")) {
				return nil, errHysteria2Link
			}
			portSpec := strings.ReplaceAll(strings.TrimSpace(query.GetRawDecoded(key)), ":", "-")
			ports, err = hysteria2Ports(portSpec)
			if err != nil {
				return nil, err
			}
		}
	}
	settings, err := marshalRawObjectOmitNull(&conf.HysteriaClientConfig{
		Version: 2, Address: parseAddress(parsed.URL.Hostname()), Port: uint16(ports.Range[0].From),
	})
	if err != nil {
		return nil, err
	}
	auth := decodedUserInfo(parsed.URL)
	stream := &conf.StreamConfig{
		Network:          new(conf.TransportProtocol("hysteria")),
		HysteriaSettings: &conf.HysteriaConfig{Version: 2, Auth: auth},
	}
	if err := parseSecurityFromParsedURI(parsed, stream); err != nil {
		return nil, err
	}
	mask := &conf.FinalMask{}
	if obfs := strings.ToLower(strings.TrimSpace(query.Get("obfs"))); obfs != "" && obfs != "none" {
		password := query.GetRawDecoded("obfs-password")
		if obfs != "salamander" || len(password) < 4 {
			return nil, errHysteria2Link
		}
		raw, err := marshalRawObjectOmitNull(&conf.Salamander{Password: password})
		if err != nil {
			return nil, err
		}
		mask.Udp = append(mask.Udp, conf.Mask{Type: "salamander", Settings: &raw})
	} else if query.GetRawDecoded("obfs-password") != "" {
		return nil, errHysteria2Link
	}
	if len(ports.Range) > 1 || ports.Range[0].From != ports.Range[0].To {
		interval := int64(30)
		if query.Has("hop-interval") {
			interval, err = strconv.ParseInt(strings.TrimSpace(query.Get("hop-interval")), 10, 32)
			if err != nil || interval < 5 {
				return nil, errHysteria2Link
			}
		}
		raw, err := marshalRawObjectOmitNull(&conf.UDPHop{
			Mode: "intervalLocal,intervalRemote", RemotePorts: ports,
			Interval: conf.Int32Range{Left: int32(interval), Right: int32(interval), From: int32(interval), To: int32(interval)},
		})
		if err != nil {
			return nil, err
		}
		// The core wraps UDP masks in reverse order; hopping must wrap the raw socket.
		mask.Udp = append(mask.Udp, conf.Mask{Type: "udphop", Settings: &raw})
	} else if query.Has("hop-interval") {
		return nil, errHysteria2Link
	}
	if query.Get("up") != "" || query.Get("down") != "" {
		mask.QuicParams = &conf.QuicParamsConfig{
			Congestion: "brutal", BrutalUp: conf.Bandwidth(query.Get("up")), BrutalDown: conf.Bandwidth(query.Get("down")),
		}
	}
	if len(mask.Udp) > 0 || mask.QuicParams != nil {
		stream.FinalMask = mask
	}
	return &conf.OutboundDetourConfig{
		Protocol: "hysteria", Tag: parsed.Fragment, Settings: &settings, StreamSetting: stream,
	}, nil
}

func hysteria2ShareLink(outbound conf.OutboundDetourConfig) (*url.URL, error) {
	settings, err := decodeOutboundSettings[conf.HysteriaClientConfig](outbound)
	if err != nil {
		return nil, err
	}
	stream := outbound.StreamSetting
	if settings.Version != 2 || isMissingAddress(settings.Address) || settings.Port == 0 || stream == nil ||
		stream.Security != "tls" || stream.HysteriaSettings == nil || stream.HysteriaSettings.Version != 2 {
		return nil, errHysteria2Link
	}
	network := stream.Network
	if stream.Method != nil {
		network = stream.Method
	}
	if network == nil || *network != "hysteria" {
		return nil, errHysteria2Link
	}
	host := strings.Trim(settings.Address.String(), "[]")
	link := &url.URL{
		Scheme: "hysteria2", User: url.User(stream.HysteriaSettings.Auth),
		Host: net.JoinHostPort(host, strconv.Itoa(int(settings.Port))), Fragment: getOutboundName(outbound),
	}
	// Reuse the existing TLS field projection; Hysteria does not use type/security.
	streamSettingsQuery(outbound, link)
	query := link.Query()
	query.Del("type")
	query.Del("security")
	query.Del("fm")
	if tls := stream.TLSSettings; tls != nil {
		remaining := *tls
		remaining.ServerName, remaining.Fingerprint, remaining.ECHConfigList = "", "", ""
		remaining.PinnedPeerCertSha256, remaining.VerifyPeerCertByName = "", ""
		remaining.ALPN = nil
		if !reflect.DeepEqual(remaining, conf.TLSConfig{}) {
			return nil, errHysteria2Link
		}
		if _, err := tls.Build(); err != nil {
			return nil, errHysteria2Link
		}
	}
	if mask := stream.FinalMask; mask != nil {
		if len(mask.Tcp) > 0 {
			return nil, errHysteria2Link
		}
		for index, entry := range mask.Udp {
			if entry.Settings == nil {
				return nil, errHysteria2Link
			}
			switch entry.Type {
			case "salamander":
				var obfs conf.Salamander
				if err := json.Unmarshal(*entry.Settings, &obfs); err != nil || index != 0 ||
					len(obfs.Password) < 4 || obfs.PacketSize != (conf.Int32Range{}) {
					return nil, errHysteria2Link
				}
				query.Set("obfs", "salamander")
				query.Set("obfs-password", obfs.Password)
			case "udphop":
				var hop struct {
					conf.UDPHop
					Sockopt *json.RawMessage `json:"sockopt"`
				}
				if err := json.Unmarshal(*entry.Settings, &hop); err != nil || index != len(mask.Udp)-1 ||
					hop.Mode != "intervalLocal,intervalRemote" || len(hop.RemoteIPs) > 0 || hop.Sockopt != nil ||
					hop.Interval.From < 5 || hop.Interval.From != hop.Interval.To {
					return nil, errHysteria2Link
				}
				ports, err := hysteria2Ports(hop.RemotePorts.String())
				if err != nil || (len(ports.Range) == 1 && ports.Range[0].From == ports.Range[0].To) {
					return nil, errHysteria2Link
				}
				link.Host = net.JoinHostPort(host, ports.String())
				if hop.Interval.From != 30 {
					query.Set("hop-interval", strconv.Itoa(int(hop.Interval.From)))
				}
			default:
				return nil, errHysteria2Link
			}
		}
		// QUIC bandwidth/tuning is client-local, not part of a standard share URI.
	}
	link.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")
	return link, nil
}
