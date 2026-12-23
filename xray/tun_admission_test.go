package xray

import (
	"bytes"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/tun"
)

type admissionTestConn struct {
	remote net.Addr
	reader *bytes.Reader
	closed atomic.Int32
}

func newAdmissionTestConn(remote net.Addr, payload []byte) *admissionTestConn {
	return &admissionTestConn{
		remote: remote,
		reader: bytes.NewReader(payload),
	}
}

func (c *admissionTestConn) Read(p []byte) (int, error)  { return c.reader.Read(p) }
func (c *admissionTestConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *admissionTestConn) Close() error                { c.closed.Add(1); return nil }
func (c *admissionTestConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
}
func (c *admissionTestConn) RemoteAddr() net.Addr             { return c.remote }
func (c *admissionTestConn) SetDeadline(time.Time) error      { return nil }
func (c *admissionTestConn) SetReadDeadline(time.Time) error  { return nil }
func (c *admissionTestConn) SetWriteDeadline(time.Time) error { return nil }

func newTestTunInstance(t *testing.T) (*core.Instance, []*tun.Handler) {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"inbounds": []any{
			map[string]any{
				"tag":      "tun-in-1",
				"protocol": "tun",
				"settings": map[string]any{"name": "libxray-test-tun-1", "mtu": 1500},
			},
			map[string]any{
				"tag":      "tun-in-2",
				"protocol": "tun",
				"settings": map[string]any{"name": "libxray-test-tun-2", "mtu": 1500},
			},
		},
		"outbounds": []any{
			map[string]any{"tag": "direct", "protocol": "freedom"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	server, err := newXrayInstance(string(cfg))
	if err != nil {
		t.Fatalf("newXrayInstance failed: %v", err)
	}
	var handlers []*tun.Handler
	for _, h := range server.Inbound.ListHandlers(server.Ctx) {
		if th, ok := h.Proxy.(*tun.Handler); ok {
			handlers = append(handlers, th)
		}
	}
	if len(handlers) != 2 {
		_ = server.Close()
		t.Fatalf("found %d *tun.Handler instances, want 2", len(handlers))
	}
	return server, handlers
}

func TestSetTunFlowAdmission(t *testing.T) {
	t.Cleanup(func() {
		coreServerMu.Lock()
		server := coreServer
		coreServer = nil
		tunFlowAdmission = nil
		coreServerMu.Unlock()
		if server != nil {
			_ = server.Close()
		}
	})

	tcpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpListener.Close()

	var tcpAccepted atomic.Int32
	doneTCP := make(chan struct{})
	go func() {
		defer close(doneTCP)
		for {
			conn, err := tcpListener.Accept()
			if err != nil {
				return
			}
			tcpAccepted.Add(1)
			_ = conn.Close()
		}
	}()

	udpListener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpListener.Close()

	var udpReceived atomic.Int32
	udpGotCh := make(chan struct{}, 8)
	doneUDP := make(chan struct{})
	go func() {
		defer close(doneUDP)
		buf := make([]byte, 128)
		for {
			if _, _, err := udpListener.ReadFrom(buf); err != nil {
				return
			}
			udpReceived.Add(1)
			select {
			case udpGotCh <- struct{}{}:
			default:
			}
		}
	}()

	tcpAddr := tcpListener.Addr().(*net.TCPAddr)
	tcpDest := xnet.TCPDestination(xnet.IPAddress(tcpAddr.IP), xnet.Port(tcpAddr.Port))
	tcpSrc := &net.TCPAddr{IP: net.IPv4(198, 18, 0, 1), Port: 49152}

	udpAddr := udpListener.LocalAddr().(*net.UDPAddr)
	udpDest := xnet.UDPDestination(xnet.IPAddress(udpAddr.IP), xnet.Port(udpAddr.Port))
	udpSrc := &net.UDPAddr{IP: net.IPv4(198, 18, 0, 1), Port: 49153}

	server, handlers := newTestTunInstance(t)

	// 1. Pre-start registration attaches to every TUN inbound via the same helper RunXray calls.
	var firstCalls atomic.Int32
	var gotSource, gotDest xnet.Destination
	setTunFlowAdmission(func(source, destination xnet.Destination) bool {
		firstCalls.Add(1)
		gotSource = source
		gotDest = destination
		return false
	})

	coreServerMu.Lock()
	attachTunFlowAdmissionLocked(server)
	coreServer = server
	coreServerMu.Unlock()

	for i, handler := range handlers {
		deniedTCP := newAdmissionTestConn(tcpSrc, []byte("blocked"))
		handler.HandleConnection(deniedTCP, tcpDest)
		if deniedTCP.closed.Load() != 1 {
			t.Fatalf("handler[%d] denied TCP conn closed %d times, want 1", i, deniedTCP.closed.Load())
		}
		deniedUDP := newAdmissionTestConn(udpSrc, []byte("blocked-udp"))
		handler.HandleConnection(deniedUDP, udpDest)
		if deniedUDP.closed.Load() != 1 {
			t.Fatalf("handler[%d] denied UDP conn closed %d times, want 1", i, deniedUDP.closed.Load())
		}
	}
	if firstCalls.Load() != 4 {
		t.Fatalf("first callback calls = %d, want 4", firstCalls.Load())
	}
	if gotSource != xnet.DestinationFromAddr(udpSrc) || gotDest != udpDest {
		t.Fatalf("last callback got (%v, %v), want (%v, %v)", gotSource, gotDest, xnet.DestinationFromAddr(udpSrc), udpDest)
	}
	if tcpAccepted.Load() != 0 {
		t.Fatalf("denied TCP flows reached outbound listener (%d accepts)", tcpAccepted.Load())
	}
	if udpReceived.Load() != 0 {
		t.Fatalf("denied UDP flows reached outbound listener (%d packets)", udpReceived.Load())
	}

	// 2. Live replacement updates every TUN inbound on the active managed instance.
	var secondCalls atomic.Int32
	setTunFlowAdmission(func(source, destination xnet.Destination) bool {
		secondCalls.Add(1)
		return true
	})

	for i, handler := range handlers {
		allowedTCP := newAdmissionTestConn(tcpSrc, []byte("ok"))
		handler.HandleConnection(allowedTCP, tcpDest)
		if allowedTCP.closed.Load() != 1 {
			t.Fatalf("handler[%d] allowed TCP conn closed %d times, want 1", i, allowedTCP.closed.Load())
		}
	}
	allowedUDP := newAdmissionTestConn(udpSrc, []byte("ok-udp"))
	handlers[1].HandleConnection(allowedUDP, udpDest)
	select {
	case <-udpGotCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for allowed UDP packet")
	}
	if firstCalls.Load() != 4 {
		t.Fatalf("stale callback still invoked: calls = %d, want 4", firstCalls.Load())
	}
	if secondCalls.Load() != 3 {
		t.Fatalf("replacement callback calls = %d, want 3", secondCalls.Load())
	}
	if tcpAccepted.Load() != 2 {
		t.Fatalf("allowed TCP flows accepted = %d, want 2", tcpAccepted.Load())
	}

	// 3. StopXray clears coreServer while retaining the previously registered callback for the next instance.
	var persistCalls atomic.Int32
	setTunFlowAdmission(func(source, destination xnet.Destination) bool {
		persistCalls.Add(1)
		return false
	})
	if err := StopXray(); err != nil {
		t.Fatalf("StopXray failed: %v", err)
	}

	restarted, restartedHandlers := newTestTunInstance(t)
	coreServerMu.Lock()
	attachTunFlowAdmissionLocked(restarted)
	coreServer = restarted
	coreServerMu.Unlock()

	deniedAfterRestart := newAdmissionTestConn(tcpSrc, []byte("blocked-after-restart"))
	restartedHandlers[0].HandleConnection(deniedAfterRestart, tcpDest)
	restartedHandlers[1].HandleConnection(newAdmissionTestConn(udpSrc, []byte("blocked-udp-after-restart")), udpDest)
	if persistCalls.Load() != 2 {
		t.Fatalf("persisted callback calls after restart = %d, want 2", persistCalls.Load())
	}
	if tcpAccepted.Load() != 2 {
		t.Fatalf("denied flow after restart reached outbound listener (%d accepts)", tcpAccepted.Load())
	}

	// 4. Live clear with setTunFlowAdmission(nil) restores default pass-through.
	setTunFlowAdmission(nil)
	passThroughConn := newAdmissionTestConn(tcpSrc, []byte("pass"))
	restartedHandlers[0].HandleConnection(passThroughConn, tcpDest)
	if persistCalls.Load() != 2 {
		t.Fatalf("cleared callback still invoked: calls = %d, want 2", persistCalls.Load())
	}
	if tcpAccepted.Load() != 3 {
		t.Fatalf("pass-through TCP flow accepted = %d, want 3", tcpAccepted.Load())
	}

	if err := StopXray(); err != nil {
		t.Fatalf("final StopXray failed: %v", err)
	}
	_ = tcpListener.Close()
	_ = udpListener.Close()
	<-doneTCP
	<-doneUDP
}
