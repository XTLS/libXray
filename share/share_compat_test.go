package share

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xtls/xray-core/infra/conf"
)

const (
	// Valid 32-byte Base64 WireGuard keys for tests (secret key includes both '+' and '/').
	testWGSecretKey      = "+/8+AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0="
	testWGPublicKey      = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="
	testWGPresharedKey   = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	testRealityPublicKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

func TestShareParsingToleratesRealWorldURIQuirks(t *testing.T) {
	t.Run("unescaped percent and spaces in fragment", func(t *testing.T) {
		links := strings.Join([]string{
			"vless://" + testShareUUID + "@one.example:443?encryption=none&security=tls#Node 100% Fast [IR]",
			"trojan://abc+def@two.example:443?peer=sni.example#Trojan 50% + Test",
			"hy2://pass+word@three.example:443?peer=hy.example#Hy2 99% Fast",
		}, "\n")
		cfg, err := convertShareLinksWithKeyForTest("\uFEFF"+links, "")
		require.NoError(t, err)
		require.Len(t, cfg.OutboundConfigs, 3)

		assert.Equal(t, "Node 100% Fast [IR]", cfg.OutboundConfigs[0].Tag)

		assert.Equal(t, "Trojan 50% + Test", cfg.OutboundConfigs[1].Tag)
		var trojanSettings conf.TrojanClientConfig
		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[1].Settings, &trojanSettings))
		assert.Equal(t, "abc+def", trojanSettings.Password)
		require.NotNil(t, cfg.OutboundConfigs[1].StreamSetting.TLSSettings)
		assert.Equal(t, "sni.example", cfg.OutboundConfigs[1].StreamSetting.TLSSettings.ServerName)

		assert.Equal(t, "Hy2 99% Fast", cfg.OutboundConfigs[2].Tag)
		assert.Equal(t, "pass+word", cfg.OutboundConfigs[2].StreamSetting.HysteriaSettings.Auth)
		assert.Equal(t, "hy.example", cfg.OutboundConfigs[2].StreamSetting.TLSSettings.ServerName)
	})

	t.Run("case insensitive scheme type security mode and type=gun", func(t *testing.T) {
		links := strings.Join([]string{
			"VLESS://" + testShareUUID + "@gun.example:443?encryption=none&type=gun&serviceName=svc&mode=MULTI&security=TLS&sni=gun.example&fp=NONE#GunNode",
			"TROJAN://secret@bare-trojan.example:443#BareTrojan",
			"VLESS://" + testShareUUID + "@reality.example:443?encryption=none&type=TCP&security=REALITY&sni=www.example.com&pbk=" + testRealityPublicKey + "=&fp=none#PaddedPBK",
		}, "\n")
		data, err := ConvertShareLinksToXrayJson(links, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 3)

		assert.Equal(t, conf.TransportProtocol("grpc"), *cfg.OutboundConfigs[0].StreamSetting.Network)
		require.NotNil(t, cfg.OutboundConfigs[0].StreamSetting.GRPCSettings)
		assert.True(t, cfg.OutboundConfigs[0].StreamSetting.GRPCSettings.MultiMode)
		assert.Equal(t, "tls", cfg.OutboundConfigs[0].StreamSetting.Security)
		assert.Equal(t, "", cfg.OutboundConfigs[0].StreamSetting.TLSSettings.Fingerprint)

		// Bare trojan:// with no query defaults to TLS.
		require.NotNil(t, cfg.OutboundConfigs[1].StreamSetting)
		assert.Equal(t, "tls", cfg.OutboundConfigs[1].StreamSetting.Security)

		// Padded Base64 pbk normalized to RawURLEncoding and fp=none normalized to "".
		require.NotNil(t, cfg.OutboundConfigs[2].StreamSetting.REALITYSettings)
		assert.Equal(t, testRealityPublicKey, cfg.OutboundConfigs[2].StreamSetting.REALITYSettings.Password)
		assert.Equal(t, "", cfg.OutboundConfigs[2].StreamSetting.REALITYSettings.Fingerprint)
	})

	t.Run("ech with unescaped plus and equals", func(t *testing.T) {
		link := "hysteria2://pw@hy2.example:8443/?ech=AAj+DQAEAAAAAA==&sni=real.example&sni=second.example"
		data, err := ConvertShareLinksToXrayJson(link, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 1)
		tls := cfg.OutboundConfigs[0].StreamSetting.TLSSettings
		assert.Equal(t, "AAj+DQAEAAAAAA==", tls.ECHConfigList)
		assert.Equal(t, "real.example", tls.ServerName)
	})
}

func TestVMessLegacyAndStandardAlignedWithV2rayN(t *testing.T) {
	t.Run("legacy base64 json transports and types", func(t *testing.T) {
		cases := []struct {
			name    string
			payload string
			check   func(*testing.T, conf.OutboundDetourConfig)
		}{
			{
				name:    "ws tls with string port and sni fallback to host",
				payload: `{"v":"2","ps":"WS TLS","add":"1.2.3.4","port":"443","id":"` + testShareUUID + `","aid":"0","scy":"","net":"ws","type":"none","host":"cdn.example.com","path":"/ws?ed=2048","tls":"tls","alpn":"h2,http/1.1","fp":"chrome","insecure":"1"}`,
				check: func(t *testing.T, ob conf.OutboundDetourConfig) {
					assert.Equal(t, "WS TLS", ob.Tag)
					var s conf.VMessOutboundConfig
					require.NoError(t, json.Unmarshal(*ob.Settings, &s))
					assert.Equal(t, uint16(443), s.Port)
					assert.Equal(t, "auto", s.Security)
					require.NotNil(t, ob.StreamSetting.WSSettings)
					assert.Equal(t, "cdn.example.com", ob.StreamSetting.WSSettings.Host)
					assert.Equal(t, "/ws?ed=2048", ob.StreamSetting.WSSettings.Path)
					require.NotNil(t, ob.StreamSetting.TLSSettings)
					assert.Equal(t, "cdn.example.com", ob.StreamSetting.TLSSettings.ServerName)
					assert.False(t, ob.StreamSetting.TLSSettings.AllowInsecure)
				},
			},
			{
				name:    "grpc numeric port with type=none",
				payload: `{"v":2,"ps":"gRPC","add":"grpc.example.com","port":8443,"id":"` + testShareUUID + `","aid":0,"scy":"aes-128-gcm","net":"grpc","type":"none","host":"auth.example","path":"myService","tls":"tls","sni":"grpc.example.com"}`,
				check: func(t *testing.T, ob conf.OutboundDetourConfig) {
					assert.Equal(t, "gRPC", ob.Tag)
					require.NotNil(t, ob.StreamSetting.GRPCSettings)
					assert.Equal(t, "auth.example", ob.StreamSetting.GRPCSettings.Authority)
					assert.Equal(t, "myService", ob.StreamSetting.GRPCSettings.ServiceName)
					assert.False(t, ob.StreamSetting.GRPCSettings.MultiMode)
				},
			},
			{
				name:    "tcp http header",
				payload: `{"v":"2","ps":"TCP HTTP","add":"tcp.example.com","port":80,"id":"` + testShareUUID + `","scy":"chacha20-poly1305","net":"tcp","type":"http","host":"h1.example,h2.example","path":"/a,/b","tls":""}`,
				check: func(t *testing.T, ob conf.OutboundDetourConfig) {
					require.NotNil(t, ob.StreamSetting.RAWSettings)
					assert.Contains(t, string(ob.StreamSetting.RAWSettings.HeaderConfig), `"type":"http"`)
				},
			},
			{
				name:    "xhttp with mode",
				payload: `{"v":2,"ps":"XHTTP","add":"xhttp.example.com","port":443,"id":"` + testShareUUID + `","scy":"none","net":"xhttp","type":"stream-up","host":"x.example","path":"/xh","tls":"tls","sni":"xhttp.example.com","vcn":"xhttp.example.com","pcs":"` + strings.Repeat("ab", 32) + `"}`,
				check: func(t *testing.T, ob conf.OutboundDetourConfig) {
					require.NotNil(t, ob.StreamSetting.XHTTPSettings)
					assert.Equal(t, "stream-up", ob.StreamSetting.XHTTPSettings.Mode)
					assert.Equal(t, "x.example", ob.StreamSetting.XHTTPSettings.Host)
					assert.Equal(t, "/xh", ob.StreamSetting.XHTTPSettings.Path)
					assert.Equal(t, "xhttp.example.com", ob.StreamSetting.TLSSettings.VerifyPeerCertByName)
				},
			},
			{
				name:    "unknown legacy cipher falls back to auto",
				payload: `{"v":"2","ps":"LegacyCipher","add":"vm.example.com","port":443,"id":"` + testShareUUID + `","scy":"aes-256-cfb","net":"ws","path":"/"}`,
				check: func(t *testing.T, ob conf.OutboundDetourConfig) {
					var s conf.VMessOutboundConfig
					require.NoError(t, json.Unmarshal(*ob.Settings, &s))
					assert.Equal(t, "auto", s.Security)
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				for _, enc := range []struct {
					label string
					val   string
				}{
					{"std", base64.StdEncoding.EncodeToString([]byte(tc.payload))},
					{"rawurl", base64.RawURLEncoding.EncodeToString([]byte(tc.payload))},
				} {
					t.Run(enc.label, func(t *testing.T) {
						data, err := ConvertShareLinksToXrayJson("vmess://"+enc.val, "")
						require.NoError(t, err)
						requireProjectedOutboundsBuild(t, data)
						var cfg conf.Config
						require.NoError(t, json.Unmarshal(data, &cfg))
						require.Len(t, cfg.OutboundConfigs, 1)
						tc.check(t, cfg.OutboundConfigs[0])
					})
				}
			})
		}
	})

	t.Run("standard vmess unknown encryption falls back to auto", func(t *testing.T) {
		data, err := ConvertShareLinksToXrayJson("vmess://"+testShareUUID+"@qv2ray.net:31415?encryption=aes-256-cfb#Std", "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)
		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		var s conf.VMessOutboundConfig
		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &s))
		assert.Equal(t, "auto", s.Security)
	})
}

func TestShadowsocksAlignedWithV2rayN(t *testing.T) {
	t.Run("legacy full base64 with special password and ipv6", func(t *testing.T) {
		link1 := "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:p:w@rd@ss.example.com:8388")) + "#Legacy%20SS"
		link2 := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:secret@[2001:db8::1]:8389")) + "/#Legacy%20IPv6"

		data, err := ConvertShareLinksToXrayJson(link1+"\n"+link2, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 2)

		var s1, s2 conf.ShadowsocksClientConfig
		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &s1))
		assert.Equal(t, "aes-256-gcm", s1.Cipher)
		assert.Equal(t, "p:w@rd", s1.Password)
		assert.Equal(t, uint16(8388), s1.Port)
		assert.Equal(t, "Legacy SS", cfg.OutboundConfigs[0].Tag)

		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[1].Settings, &s2))
		assert.Equal(t, parseAddress("2001:db8::1"), s2.Address)
		assert.Equal(t, uint16(8389), s2.Port)
	})

	t.Run("sip002 plain userinfo decodes once", func(t *testing.T) {
		for _, tc := range []struct {
			uri  string
			pass string
		}{
			{"ss://aes-128-gcm:p%2541ss@1.2.3.4:8388#demo", "p%41ss"},
			{"ss://aes-128-gcm:p%25ss@1.2.3.4:8388#demo", "p%ss"},
			{"ss://aes-128-gcm:a%3Ab%2Fc%2B%3D@1.2.3.4:8388#demo", "a:b/c+="},
			{"ss://2022-blake3-aes-256-gcm:" + testWGSecretKey + "@1.2.3.4:8388#ss2022-raw-slash", testWGSecretKey},
		} {
			data, err := ConvertShareLinksToXrayJson(tc.uri, "")
			require.NoError(t, err)
			requireProjectedOutboundsBuild(t, data)
			var cfg conf.Config
			require.NoError(t, json.Unmarshal(data, &cfg))
			var s conf.ShadowsocksClientConfig
			require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &s))
			assert.Equal(t, tc.pass, s.Password)
		}
	})

	t.Run("sip002 plugins obfs-local and v2ray-plugin", func(t *testing.T) {
		obfsLink := "ss://" + ssUserB64("aes-128-gcm", "pass123") + "@1.2.3.4:8388/?plugin=obfs-local;obfs=http;obfs-host=example.com#ss-obfs"
		v2pLink := "ss://" + ssUserB64("aes-128-gcm", "pass123") + "@1.2.3.4:443/?plugin=v2ray-plugin;mode=websocket;tls;host=ws.example.com;path=/ws%5C%3D1;mux=0#ss-v2p"
		badMuxLink := "ss://" + ssUserB64("aes-128-gcm", "pass123") + "@1.2.3.4:443/?plugin=v2ray-plugin;mode=websocket;mux=4#ss-bad-mux"

		data, err := ConvertShareLinksToXrayJson(obfsLink+"\n"+v2pLink+"\n"+badMuxLink, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 2)

		require.NotNil(t, cfg.OutboundConfigs[0].StreamSetting.RAWSettings)
		assert.Contains(t, string(cfg.OutboundConfigs[0].StreamSetting.RAWSettings.HeaderConfig), "example.com")

		require.NotNil(t, cfg.OutboundConfigs[1].StreamSetting.WSSettings)
		assert.Equal(t, "ws.example.com", cfg.OutboundConfigs[1].StreamSetting.WSSettings.Host)
		assert.Equal(t, "/ws=1", cfg.OutboundConfigs[1].StreamSetting.WSSettings.Path)
		assert.Equal(t, "tls", cfg.OutboundConfigs[1].StreamSetting.Security)
		assert.Equal(t, "ws.example.com", cfg.OutboundConfigs[1].StreamSetting.TLSSettings.ServerName)
	})

	t.Run("sip008 object and array documents", func(t *testing.T) {
		for _, doc := range []string{
			`{"version":1,"servers":[{"remarks":"SIP008 Obj","server":"example.com","server_port":"8388","password":"secret","method":"chacha20-ietf-poly1305"}]}`,
			`[{"remarks":"SIP008 Arr","server":"example.com","server_port":8388,"password":"secret","method":"aes-128-gcm","plugin":"simple-obfs","plugin_opts":"obfs=http;obfs-host=obfs.example"}]`,
		} {
			data, err := ConvertShareLinksToXrayJson(doc, "")
			require.NoError(t, err)
			requireProjectedOutboundsBuild(t, data)
			assertShareOutbounds(t, data, 1)
		}
	})
}

func TestSocksVariantsAlignedWithV2rayN(t *testing.T) {
	links := strings.Join([]string{
		"socks://YWRtaW46YWRtaW5AMS4yLjMuNDoxMDgw#legacy-std",
		"socks://dXNlcjpxd2VydHk_QDEuMi4zLjQ6MTA4MA#legacy-url",
		"socks://admin:admin@1.2.3.4:1080#plain-auth",
		"socks5://YWRtaW46YWRtaW4@1.2.3.4:1080#b64-auth",
		"socks5://1.2.3.4:1080#no-auth",
	}, "\n")
	data, err := ConvertShareLinksToXrayJson(links, "")
	require.NoError(t, err)
	requireProjectedOutboundsBuild(t, data)

	var cfg conf.Config
	require.NoError(t, json.Unmarshal(data, &cfg))
	require.Len(t, cfg.OutboundConfigs, 5)

	var s0, s1, s2, s4 conf.SocksClientConfig
	require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &s0))
	assert.Equal(t, "admin", s0.Username)
	assert.Equal(t, "admin", s0.Password)
	require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[1].Settings, &s1))
	assert.Equal(t, "qwerty?", s1.Password)
	require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[2].Settings, &s2))
	assert.Equal(t, "admin", s2.Username)
	require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[4].Settings, &s4))
	assert.Equal(t, "", s4.Username)
	assert.Equal(t, uint16(1080), s4.Port)
}

func TestWireGuardURIAndINIAndRoundTrip(t *testing.T) {
	t.Run("uri with unescaped base64 slash plus equals and round trip", func(t *testing.T) {
		link := "wireguard://" + testWGSecretKey + "@162.159.192.1:2408?publickey=" + testWGPublicKey +
			"&presharedkey=" + testWGPresharedKey +
			"&reserved=1,2,3&address=172.16.0.2/32,2606:4700:110:8a36::2/128&mtu=1280&dns=1.1.1.1,2606:4700:4700::1111#WARP%20Node"
		data, err := ConvertShareLinksToXrayJson(link, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		exported, err := ConvertXrayJsonToShareLinks(data)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(exported, "wireguard://"))
		assert.Contains(t, exported, "reserved=1%2C2%2C3")

		again, err := ConvertShareLinksToXrayJson(exported, "")
		require.NoError(t, err)
		assert.JSONEq(t, string(data), string(again))
	})

	t.Run("wg scheme and ipv6 endpoint", func(t *testing.T) {
		link := "wg://" + testWGSecretKey + "@[2001:db8::1]:51820?publickey=" + testWGPublicKey + "&reserved=AQID#WG%20v6"
		data, err := ConvertShareLinksToXrayJson(link, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)
		assert.Contains(t, string(data), `[1,2,3]`)
	})

	t.Run("wg-quick ini multi peer repeatable address dns and inline comments", func(t *testing.T) {
		ini := `
[Interface]
PrivateKey = ` + testWGSecretKey + `
Address = 172.16.0.2/32 ; inline comment
Address = 2606:4700:110:8a36::2/128
MTU = 1280
DNS = 1.1.1.1, invalid.search.domain
DNS = 2606:4700:4700::1111

[Peer]
PublicKey = ` + testWGPublicKey + `
PresharedKey = ` + testWGPresharedKey + `
Reserved = 1, 2, 3 # inline comment
Endpoint = [2001:db8::1]:51820 # inline comment

[Peer]
PublicKey = ` + testWGPublicKey + `
Endpoint = engage.cloudflareclient.com
`
		data, err := ConvertShareLinksToXrayJson(ini, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 2)

		var s0, s1 conf.WireGuardConfig
		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &s0))
		assert.Equal(t, []string{"172.16.0.2/32", "2606:4700:110:8a36::2/128"}, s0.Address)
		assert.Equal(t, []string{"1.1.1.1", "2606:4700:4700::1111"}, s0.DNS)
		assert.Equal(t, []byte{1, 2, 3}, s0.Reserved)
		assert.Equal(t, "[2001:db8::1]:51820", s0.Peers[0].Endpoint)

		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[1].Settings, &s1))
		assert.Equal(t, "engage.cloudflareclient.com:2408", s1.Peers[0].Endpoint)
	})
}

func TestJSONNormalizationLegacyVnextServersAndAllowInsecure(t *testing.T) {
	input := `{
		"outbounds": [
			{
				"protocol": "vless",
				"tag": "legacy-vless",
				"settings": {
					"vnext": [{
						"address": "vless.example.com",
						"port": 443,
						"users": [{"id": "` + testShareUUID + `", "encryption": "none", "flow": "xtls-rprx-vision"}]
					}]
				},
				"streamSettings": {
					"network": "ws",
					"security": "tls",
					"wsSettings": {"path": "/ws", "headers": {"Host": "cdn.vless.example"}},
					"tlsSettings": {"serverName": "vless.example.com", "allowInsecure": true, "fingerprint": "none"}
				}
			},
			{
				"protocol": "vmess",
				"tag": "legacy-vmess",
				"settings": {
					"vnext": [{
						"address": "vmess.example.com",
						"port": 443,
						"users": [{"id": "` + testShareUUID + `", "security": "auto", "alterId": 0}]
					}]
				},
				"streamSettings": {"network": "gun", "grpcSettings": {"serviceName": "svc"}}
			},
			{
				"protocol": "trojan",
				"tag": "legacy-trojan",
				"settings": {
					"servers": [{"address": "trojan.example.com", "port": 443, "password": "pw"}]
				},
				"streamSettings": {"security": "tls", "tlsSettings": {"serverName": "trojan.example.com", "allowInsecure": true}}
			},
			{
				"protocol": "shadowsocks",
				"tag": "legacy-ss",
				"settings": {
					"servers": [{"address": "ss.example.com", "port": 8388, "method": "aes-128-gcm", "password": "pw"}]
				}
			},
			{
				"protocol": "socks",
				"tag": "legacy-socks",
				"settings": {
					"servers": [{"address": "127.0.0.1", "port": 1080, "users": [{"user": "u", "pass": "p"}]}]
				}
			},
			{
				"protocol": "http",
				"tag": "legacy-http",
				"settings": {
					"servers": [{"address": "127.0.0.1", "port": 8080, "users": [{"user": "hu", "pass": "hp"}]}]
				}
			},
			{
				"protocol": "vless",
				"tag": "multi-vnext-rejected",
				"settings": {
					"vnext": [
						{"address": "a.example", "port": 443, "users": [{"id": "` + testShareUUID + `", "encryption": "none"}]},
						{"address": "b.example", "port": 443, "users": [{"id": "` + testShareUUID + `", "encryption": "none"}]}
					]
				}
			},
			{
				"protocol": "trojan",
				"tag": "multi-servers-rejected",
				"settings": {
					"servers": [
						{"address": "a.example", "port": 443, "password": "pw1"},
						{"address": "b.example", "port": 443, "password": "pw2"}
					]
				}
			}
		]
	}`

	data, err := ConvertShareLinksToXrayJson(input, "")
	require.NoError(t, err)
	requireProjectedOutboundsBuild(t, data)
	assert.NotContains(t, string(data), "allowInsecure")
	assert.NotContains(t, string(data), "vnext")
	assert.NotContains(t, string(data), "servers")
	assert.NotContains(t, string(data), "multi-vnext-rejected")
	assert.NotContains(t, string(data), "multi-servers-rejected")

	var cfg conf.Config
	require.NoError(t, json.Unmarshal(data, &cfg))
	require.Len(t, cfg.OutboundConfigs, 6)

	// wsSettings.headers.Host was lifted into host; fp=none was stripped.
	assert.Equal(t, "cdn.vless.example", cfg.OutboundConfigs[0].StreamSetting.WSSettings.Host)
	assert.Equal(t, "", cfg.OutboundConfigs[0].StreamSetting.TLSSettings.Fingerprint)
	// gun normalized to grpc.
	assert.Equal(t, conf.TransportProtocol("grpc"), *cfg.OutboundConfigs[1].StreamSetting.Network)
	// http outbound preserved and flattened.
	assert.Equal(t, "http", cfg.OutboundConfigs[5].Protocol)
	var httpSettings conf.HTTPClientConfig
	require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[5].Settings, &httpSettings))
	assert.Equal(t, "hu", httpSettings.Username)
	assert.Equal(t, "hp", httpSettings.Password)
}

func TestJSONNormalizationXHTTPAndTransportHostHeaders(t *testing.T) {
	t.Run("httpupgrade and xhttp headers.Host lifted and stripped for v26 Build", func(t *testing.T) {
		input := `{
			"outbounds": [
				{
					"protocol": "vless",
					"tag": "hu-header-host",
					"settings": {"address": "example.com", "port": 443, "id": "` + testShareUUID + `", "encryption": "none"},
					"streamSettings": {
						"network": "httpupgrade",
						"security": "tls",
						"httpupgradeSettings": {"path": "/up", "headers": {"Host": "cdn.example.com"}}
					}
				},
				{
					"protocol": "vless",
					"tag": "hu-both-host-and-header",
					"settings": {"address": "example.com", "port": 443, "id": "` + testShareUUID + `", "encryption": "none"},
					"streamSettings": {
						"network": "httpupgrade",
						"security": "tls",
						"httpupgradeSettings": {"host": "explicit.example.com", "path": "/up", "headers": {"Host": "dup.example.com"}}
					}
				},
				{
					"protocol": "vless",
					"tag": "xhttp-header-host-and-download",
					"settings": {"address": "example.com", "port": 443, "id": "` + testShareUUID + `", "encryption": "none"},
					"streamSettings": {
						"network": "xhttp",
						"security": "tls",
						"tlsSettings": {"serverName": "example.com"},
						"xhttpSettings": {
							"path": "/xh",
							"mode": "STREAM-UP",
							"headers": {"Host": "xh.example.com"},
							"extra": {
								"headers": {"Host": "extra.example.com"},
								"downloadSettings": {
									"address": "dl.example.com",
									"port": 443,
									"network": "xhttp",
									"security": "tls",
									"tlsSettings": {"serverName": "dl.example.com", "allowInsecure": true, "fingerprint": "none"},
									"xhttpSettings": {
										"path": "/dl",
										"extra": {"headers": {"Host": "dl-cdn.example.com"}}
									}
								}
							}
						}
					}
				}
			]
		}`
		data, err := ConvertShareLinksToXrayJson(input, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)
		assert.NotContains(t, string(data), "allowInsecure")

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 3)
		assert.Equal(t, "cdn.example.com", cfg.OutboundConfigs[0].StreamSetting.HTTPUPGRADESettings.Host)
		assert.Equal(t, "explicit.example.com", cfg.OutboundConfigs[1].StreamSetting.HTTPUPGRADESettings.Host)
		assert.Equal(t, "xh.example.com", cfg.OutboundConfigs[2].StreamSetting.XHTTPSettings.Host)
		assert.Equal(t, "stream-up", cfg.OutboundConfigs[2].StreamSetting.XHTTPSettings.Mode)
	})

	t.Run("XHTTP extra headers.Host lifts to outer host in both URI and JSON", func(t *testing.T) {
		extraJSON := `{"headers":{"Host":"from-extra.example.com"},"downloadSettings":{"address":"dl.example.com","port":443,"network":"gun","security":"tls","tlsSettings":{"serverName":"dl.example.com","allowInsecure":true,"fingerprint":"none"}}}`
		uri := "vless://" + testShareUUID + "@example.com:443?encryption=none&type=xhttp&path=%2Fxh&security=tls&sni=example.com&extra=" + url.QueryEscape(extraJSON) + "#XHTTP-URI"
		data, err := ConvertShareLinksToXrayJson(uri, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)
		assert.NotContains(t, string(data), "allowInsecure")
		var uriCfg conf.Config
		require.NoError(t, json.Unmarshal(data, &uriCfg))
		require.Len(t, uriCfg.OutboundConfigs, 1)
		assert.Equal(t, "from-extra.example.com", uriCfg.OutboundConfigs[0].StreamSetting.XHTTPSettings.Host)
		assert.NotContains(t, string(uriCfg.OutboundConfigs[0].StreamSetting.XHTTPSettings.Extra), `"host"`)

		jsonOnlyExtra := `{"outbounds":[{"protocol":"vless","tag":"extra-only-host","settings":{"address":"example.com","port":443,"id":"` + testShareUUID + `","encryption":"none"},"streamSettings":{"network":"xhttp","security":"tls","tlsSettings":{"serverName":"example.com"},"xhttpSettings":{"path":"/xh","extra":{"headers":{"Host":"extra-only.example.com"}}}}}]}`
		extraData, err := ConvertShareLinksToXrayJson(jsonOnlyExtra, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, extraData)
		var extraCfg conf.Config
		require.NoError(t, json.Unmarshal(extraData, &extraCfg))
		require.Len(t, extraCfg.OutboundConfigs, 1)
		assert.Equal(t, "extra-only.example.com", extraCfg.OutboundConfigs[0].StreamSetting.XHTTPSettings.Host)
		assert.NotContains(t, string(extraCfg.OutboundConfigs[0].StreamSetting.XHTTPSettings.Extra), `"host"`)
	})

	t.Run("mixed-case JSON container keys and legacy gunSettings still normalize", func(t *testing.T) {
		mixedCaseJSON := `{"outbounds":[` +
			`{"protocol":"vless","tag":"mixed-case","Settings":{"Vnext":[{"Address":"mixed.example.com","Port":443,"Users":[{"ID":"` + testShareUUID + `","Encryption":"none"}]}]},"StreamSettings":{"Security":"tls","TLSSettings":{"ServerName":"mixed.example.com","AllowInsecure":true,"Fingerprint":"none"}}},` +
			`{"protocol":"vless","tag":"legacy-gun","settings":{"vnext":[{"address":"gun.example.com","port":443,"users":[{"id":"` + testShareUUID + `","encryption":"none"}]}]},"streamSettings":{"network":"gun","security":"tls","tlsSettings":{"serverName":"gun.example.com"},"gunSettings":{"serviceName":"my-svc","multiMode":true}}}` +
			`]}`
		mixedData, err := ConvertShareLinksToXrayJson(mixedCaseJSON, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, mixedData)
		assert.NotContains(t, strings.ToLower(string(mixedData)), "allowinsecure")

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(mixedData, &cfg))
		require.Len(t, cfg.OutboundConfigs, 2)
		require.NotNil(t, cfg.OutboundConfigs[1].StreamSetting.GRPCSettings)
		assert.Equal(t, "my-svc", cfg.OutboundConfigs[1].StreamSetting.GRPCSettings.ServiceName)
		assert.True(t, cfg.OutboundConfigs[1].StreamSetting.GRPCSettings.MultiMode)
	})
}

func TestLegacyVMessToleranceAndEdgeCases(t *testing.T) {
	t.Run("tolerates bool/int insecure, non-int v/aid, tls string/bool variants, and stale type", func(t *testing.T) {
		links := []string{
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2.0","ps":"BoolInsecure","add":"vm.example.com","port":443,"id":"`+testShareUUID+`","aid":"auto","scy":"auto","net":"ws","path":"/ws","tls":"tls","insecure":true}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TlsFalseStr","add":"vm.example.com","port":80,"id":"`+testShareUUID+`","aid":0,"scy":"auto","net":"ws","path":"/ws","tls":"false","insecure":0}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TlsZeroStr","add":"vm.example.com","port":80,"id":"`+testShareUUID+`","tls":"0"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TlsFalseBool","add":"vm.example.com","port":80,"id":"`+testShareUUID+`","tls":false}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TlsTrueBool","add":"vm.example.com","port":443,"id":"`+testShareUUID+`","tls":true}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TlsStr1","add":"vm.example.com","port":"443","id":"`+testShareUUID+`","tls":"1"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TlsStrTrue","add":"vm.example.com","port":"443","id":"`+testShareUUID+`","tls":"true"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"GrpcStaleType","add":"grpc.example.com","port":443,"id":"`+testShareUUID+`","net":"grpc","type":"http","path":"svc","tls":"tls"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"XhttpStaleType","add":"xh.example.com","port":443,"id":"`+testShareUUID+`","net":"xhttp","type":"http","path":"/xh","tls":"tls"}`)),
		}
		data, err := ConvertShareLinksToXrayJson(strings.Join(links, "\n"), "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 9)
		assert.Equal(t, "tls", cfg.OutboundConfigs[0].StreamSetting.Security)
		assert.Equal(t, "none", cfg.OutboundConfigs[1].StreamSetting.Security)
		assert.Equal(t, "none", cfg.OutboundConfigs[2].StreamSetting.Security)
		assert.Equal(t, "none", cfg.OutboundConfigs[3].StreamSetting.Security)
		assert.Equal(t, "tls", cfg.OutboundConfigs[4].StreamSetting.Security)
		assert.Equal(t, "tls", cfg.OutboundConfigs[5].StreamSetting.Security)
		assert.Equal(t, "tls", cfg.OutboundConfigs[6].StreamSetting.Security)
		assert.False(t, cfg.OutboundConfigs[7].StreamSetting.GRPCSettings.MultiMode)
		assert.Equal(t, "", cfg.OutboundConfigs[8].StreamSetting.XHTTPSettings.Mode)
	})

	t.Run("rejects unknown/removed tls values instead of downgrading to plaintext", func(t *testing.T) {
		for _, badTLS := range []string{"xtls", "reality"} {
			link := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"Bad","add":"vm.example.com","port":443,"id":"`+testShareUUID+`","tls":"`+badTLS+`"}`))
			_, err := ConvertShareLinksToXrayJson(link, "")
			require.Error(t, err, "tls=%q should be rejected, not downgraded", badTLS)
		}
	})

	t.Run("SNI fallback uses first comma-separated host across tcp/grpc/ws", func(t *testing.T) {
		links := []string{
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"TCPHost","add":"1.2.3.4","port":443,"id":"`+testShareUUID+`","net":"tcp","type":"none","host":"cdn.example.com","tls":"tls"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"GRPCHost","add":"1.2.3.4","port":443,"id":"`+testShareUUID+`","net":"grpc","host":"grpc.example.com","path":"svc","tls":"tls"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"MultiHost","add":"1.2.3.4","port":443,"id":"`+testShareUUID+`","net":"ws","host":"cdn1.example.com, cdn2.example.com","path":"/ws","tls":"tls"}`)),
		}
		data, err := ConvertShareLinksToXrayJson(strings.Join(links, "\n"), "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 3)
		assert.Equal(t, "cdn.example.com", cfg.OutboundConfigs[0].StreamSetting.TLSSettings.ServerName)
		assert.Equal(t, "grpc.example.com", cfg.OutboundConfigs[1].StreamSetting.TLSSettings.ServerName)
		assert.Equal(t, "cdn1.example.com", cfg.OutboundConfigs[2].StreamSetting.TLSSettings.ServerName)
	})

	t.Run("accepts RFC 8259 escaped slashes in stringified extra and strips IPv6 brackets in SNI fallback", func(t *testing.T) {
		links := []string{
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"XHTTP-PHP","add":"example.com","port":443,"id":"`+testShareUUID+`","net":"xhttp","path":"/xh","tls":"tls","extra":"{\"downloadSettings\":{\"network\":\"xhttp\",\"xhttpSettings\":{\"path\":\"\/dl\"}}}"}`)),
			"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"IPv6Add","add":"[2001:db8::1]","port":443,"id":"`+testShareUUID+`","net":"tcp","tls":"tls"}`)),
		}
		data, err := ConvertShareLinksToXrayJson(strings.Join(links, "\n"), "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 2)
		assert.Contains(t, string(cfg.OutboundConfigs[0].StreamSetting.XHTTPSettings.Extra), `"/dl"`)
		assert.Equal(t, "2001:db8::1", cfg.OutboundConfigs[1].StreamSetting.TLSSettings.ServerName)
	})
}

func TestWireGuardEdgeCasesAndExportGuards(t *testing.T) {
	t.Run("URI decodes form-encoded address/dns/reserved, filters search domains, and allows mtu=0", func(t *testing.T) {
		uri := "wireguard://" + url.PathEscape(testWGSecretKey) +
			"@162.159.192.1:2408?publickey=" + url.QueryEscape(testWGPublicKey) +
			"&address=172.16.0.2%2F32%2C+2606%3A4700%3A110%3A8a36%3A%3A2%2F128" +
			"&dns=1.1.1.1%2C+8.8.8.8%2C+corp.local&reserved=1%2C+2%2C+3&mtu=0#WG-Edge"
		data, err := ConvertShareLinksToXrayJson(uri, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 1)
		var wg conf.WireGuardConfig
		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &wg))
		assert.Equal(t, []string{"172.16.0.2/32", "2606:4700:110:8a36::2/128"}, wg.Address)
		assert.Equal(t, []string{"1.1.1.1", "8.8.8.8"}, wg.DNS)
		assert.Equal(t, []byte{1, 2, 3}, wg.Reserved)
		assert.Equal(t, int32(0), wg.MTU)
	})

	t.Run("INI handles bare IPv6 endpoint without brackets", func(t *testing.T) {
		ini := "[Interface]\nPrivateKey = " + testWGSecretKey + "\nAddress = 172.16.0.2/32\n[Peer]\nPublicKey = " + testWGPublicKey + "\nEndpoint = 2001:db8::1\n"
		iniData, err := ConvertShareLinksToXrayJson(ini, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, iniData)
		var iniCfg conf.Config
		require.NoError(t, json.Unmarshal(iniData, &iniCfg))
		require.Len(t, iniCfg.OutboundConfigs, 1)
		var iniWG conf.WireGuardConfig
		require.NoError(t, json.Unmarshal(*iniCfg.OutboundConfigs[0].Settings, &iniWG))
		assert.Equal(t, "[2001:db8::1]:2408", iniWG.Peers[0].Endpoint)
	})

	t.Run("export accepts default allowedIPs/streamSettings and rejects unrepresentable fields", func(t *testing.T) {
		representable := `{"outbounds":[{"protocol":"wireguard","tag":"wg0","settings":{"secretKey":"` + testWGSecretKey + `","peers":[{"publicKey":"` + testWGPublicKey + `","endpoint":"162.159.192.1:2408","allowedIPs":["0.0.0.0/0","::0/0"]}]},"streamSettings":{"network":"raw","security":"none"}}]}`
		exported, err := ConvertXrayJsonToShareLinks([]byte(representable))
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(exported, "wireguard://"))

		unrepresentable := `{"outbounds":[` +
			`{"protocol":"wireguard","tag":"nokt","settings":{"noKernelTun":true,"secretKey":"` + testWGSecretKey + `","peers":[{"publicKey":"` + testWGPublicKey + `","endpoint":"162.159.192.1:2408"}]}},` +
			`{"protocol":"wireguard","tag":"split","settings":{"secretKey":"` + testWGSecretKey + `","peers":[{"publicKey":"` + testWGPublicKey + `","endpoint":"162.159.192.1:2408","allowedIPs":["10.0.0.0/8"]}]}},` +
			`{"protocol":"wireguard","tag":"v4only","settings":{"secretKey":"` + testWGSecretKey + `","peers":[{"publicKey":"` + testWGPublicKey + `","endpoint":"162.159.192.1:2408","allowedIPs":["0.0.0.0/0"]}]}},` +
			`{"protocol":"wireguard","tag":"v6only","settings":{"secretKey":"` + testWGSecretKey + `","peers":[{"publicKey":"` + testWGPublicKey + `","endpoint":"162.159.192.1:2408","allowedIPs":["::/0"]}]}}` +
			`]}`
		_, err = ConvertXrayJsonToShareLinks([]byte(unrepresentable))
		require.Error(t, err)
	})
}

func TestSocksAndShareURICaseAndFallbackGuards(t *testing.T) {
	t.Run("case-insensitive xhttp mode and VLESS encryption=NONE", func(t *testing.T) {
		link := "vless://" + testShareUUID + "@xhttp.example:443?encryption=NONE&type=xhttp&mode=STREAM-UP&security=tls#UpperXHTTP"
		data, err := ConvertShareLinksToXrayJson(link, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 1)
		var vless conf.VLessOutboundConfig
		require.NoError(t, json.Unmarshal(*cfg.OutboundConfigs[0].Settings, &vless))
		assert.Equal(t, "none", vless.Encryption)
		assert.Equal(t, "stream-up", cfg.OutboundConfigs[0].StreamSetting.XHTTPSettings.Mode)
	})

	t.Run("legacy Base64 socks ignores trailing query and standard socks never silently downgrades invalid transport", func(t *testing.T) {
		socksLegacyWithQuery := "socks://" + base64.StdEncoding.EncodeToString([]byte("admin:pass@1.2.3.4:1080")) + "?remarks=test#SocksQ"
		socksData, err := ConvertShareLinksToXrayJson(socksLegacyWithQuery, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, socksData)

		for _, badStandard := range []string{
			"socks5://admin:pass@1.2.3.4:1080?type=quic&security=tls#QuicTLS",
			"socks://admin:p%3Ass@1.2.3.4:1080?type=grpc&mode=guna#BadMode",
			"socks://1.2.3.4:1080?type=quic&security=tls#NoAuthQuic",
		} {
			_, err := ConvertShareLinksToXrayJson(badStandard, "")
			require.Error(t, err, "invalid standard SOCKS URI %q must fail instead of downgrading", badStandard)
		}
	})

	t.Run("empty plugin query param does not drop valid ss:// nodes", func(t *testing.T) {
		links := strings.Join([]string{
			"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pass123")) + "@1.2.3.4:8388/?plugin=#NoPlugin",
			"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pass@1.2.3.4:8388")) + "?plugin=#LegacyNoPlugin",
		}, "\n")
		data, err := ConvertShareLinksToXrayJson(links, "")
		require.NoError(t, err)
		requireProjectedOutboundsBuild(t, data)

		var cfg conf.Config
		require.NoError(t, json.Unmarshal(data, &cfg))
		require.Len(t, cfg.OutboundConfigs, 2)
	})
}
