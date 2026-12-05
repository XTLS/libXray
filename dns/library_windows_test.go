package dns_test

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	wireDNS "github.com/miekg/dns"
	"github.com/stretchr/testify/require"
	"github.com/xtls/libxray/dns"
	"github.com/xtls/libxray/xray"
)

func TestWindowsLibraryDNSWithSOCKSInbound(t *testing.T) {
	packet, err := net.ListenPacket("udp6", "[::1]:0")
	require.NoError(t, err)
	ready := make(chan struct{})
	server := &wireDNS.Server{
		PacketConn: packet, NotifyStartedFunc: func() { close(ready) },
		Handler: wireDNS.HandlerFunc(func(w wireDNS.ResponseWriter, query *wireDNS.Msg) {
			reply := new(wireDNS.Msg)
			reply.SetReply(query)
			reply.Answer = []wireDNS.RR{&wireDNS.A{
				Hdr: wireDNS.RR_Header{Name: query.Question[0].Name, Rrtype: wireDNS.TypeA, Class: wireDNS.ClassINET},
				A:   net.IPv4(192, 0, 2, 42),
			}}
			w.WriteMsg(reply)
		}),
	}
	done := make(chan error, 1)
	go func() { done <- server.ActivateAndServe() }()
	select {
	case <-ready:
	case err := <-done:
		packet.Close()
		t.Fatalf("start DNS server: %v", err)
	}
	t.Cleanup(func() {
		require.NoError(t, server.Shutdown())
		require.NoError(t, <-done)
	})

	port, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	socksPort := port.Addr().(*net.TCPAddr).Port
	require.NoError(t, port.Close())
	require.NoError(t, dns.SetDNS(packet.LocalAddr().String()))
	t.Cleanup(dns.ResetDNS)
	config := fmt.Sprintf(`{"inbounds":[{"listen":"127.0.0.1","port":%d,"protocol":"socks"}],"outbounds":[{"protocol":"freedom"}]}`, socksPort)
	require.NoError(t, xray.RunXray(config))
	t.Cleanup(func() { require.NoError(t, xray.StopXray()) })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", "libxray-uplink.test.")
	require.NoError(t, err)
	require.Len(t, ips, 1)
	require.Equal(t, "192.0.2.42", ips[0].String())
}
