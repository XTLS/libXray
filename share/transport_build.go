package share

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/infra/conf"
)

// shareTransportFields holds transport parameters from share-link queries.
type shareTransportFields struct {
	Network         string
	HeaderType      string
	Path            string
	Host            string
	KCPMTU          string
	KCPTTI          string
	GrpcAuthority   string
	GrpcServiceName string
	GrpcMode        string
	XHTTPMode       string
	ExtraJSON       string // SplitHTTP extra
	FMJSON          string // serialized FinalMask
}

func transportFieldsFromShareQuery(q shareQuery) shareTransportFields {
	network := strings.ToLower(strings.TrimSpace(q.Get("type")))
	if network == "" {
		network = "raw"
	}
	fields := shareTransportFields{
		Network:         network,
		Path:            q.Get("path"),
		Host:            q.Get("host"),
		KCPMTU:          q.Get("mtu"),
		KCPTTI:          q.Get("tti"),
		GrpcAuthority:   q.Get("authority"),
		GrpcServiceName: q.Get("serviceName"),
		GrpcMode:        q.Get("mode"),
		XHTTPMode:       q.Get("mode"),
		ExtraJSON:       q.Get("extra"),
		FMJSON:          q.Get("fm"),
	}
	if network == "raw" || network == "tcp" {
		fields.HeaderType = q.Get("headerType")
	}
	return fields
}

// buildStreamFromTransportFields builds StreamConfig from normalized share fields (no TLS).
func buildStreamFromTransportFields(t shareTransportFields) (*conf.StreamConfig, error) {
	streamSettings := &conf.StreamConfig{}
	// Preserve unknown network names so Xray-core's TransportProtocol.Build()
	// rejects unsupported transports (such as removed h2/quic).
	network := resolveShareNetwork(t.Network)
	streamSettings.Network = new(conf.TransportProtocol(network))

	switch network {
	case "raw":
		if strings.EqualFold(strings.TrimSpace(t.HeaderType), "http") {
			var request XrayRawSettingsHeaderRequest
			if t.Path != "" {
				request.Path = strings.Split(t.Path, ",")
			}
			if t.Host != "" {
				request.Headers = &XrayRawSettingsHeaderRequestHeaders{Host: strings.Split(t.Host, ",")}
			}
			header := XrayRawSettingsHeader{Type: "http", Request: &request}
			rawSettings := &conf.TCPConfig{}
			headerRawMessage, err := marshalRawObjectOmitNull(header)
			if err != nil {
				return nil, err
			}
			rawSettings.HeaderConfig = headerRawMessage
			streamSettings.RAWSettings = rawSettings
		}
	case "kcp":
		if t.KCPMTU != "" || t.KCPTTI != "" {
			mtu, err := parseKCPParameter(t.KCPMTU)
			if err != nil {
				return nil, err
			}
			tti, err := parseKCPParameter(t.KCPTTI)
			if err != nil {
				return nil, err
			}
			streamSettings.KCPSettings = &conf.KCPConfig{Mtu: mtu, Tti: tti}
		}
	case "ws":
		streamSettings.WSSettings = &conf.WebSocketConfig{Path: t.Path, Host: t.Host}
	case "grpc":
		grpcMode := strings.ToLower(strings.TrimSpace(t.GrpcMode))
		if grpcMode != "" && grpcMode != "gun" && grpcMode != "multi" {
			return nil, fmt.Errorf("unsupported gRPC share mode %q", t.GrpcMode)
		}
		streamSettings.GRPCSettings = &conf.GRPCConfig{
			Authority:   t.GrpcAuthority,
			ServiceName: t.GrpcServiceName,
			MultiMode:   grpcMode == "multi",
		}
	case "httpupgrade":
		streamSettings.HTTPUPGRADESettings = &conf.HttpUpgradeConfig{Host: t.Host, Path: t.Path}
	case "xhttp":
		xhttpSettings := &conf.SplitHTTPConfig{
			Host: t.Host,
			Path: t.Path,
			Mode: strings.ToLower(strings.TrimSpace(t.XHTTPMode)),
		}
		if t.ExtraJSON != "" {
			var extra json.RawMessage
			if err := json.Unmarshal([]byte(t.ExtraJSON), &extra); err != nil {
				return nil, err
			}
			normalizedExtra, liftedHost := normalizeJSONXHTTPExtra(extra)
			if xhttpSettings.Host == "" && liftedHost != "" {
				xhttpSettings.Host = liftedHost
			}
			xhttpSettings.Extra = normalizedExtra
		}
		streamSettings.XHTTPSettings = xhttpSettings
	}

	if t.FMJSON != "" {
		var finalMask *conf.FinalMask
		if err := json.Unmarshal([]byte(t.FMJSON), &finalMask); err != nil {
			return nil, err
		}
		streamSettings.FinalMask = finalMask
	}

	return streamSettings, nil
}

func parseKCPParameter(value string) (*uint32, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return nil, err
	}
	return new(uint32(parsed)), nil
}
