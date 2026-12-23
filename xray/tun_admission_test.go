package xray

import (
	"bytes"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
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

func TestSetTunFlowAdmission(t *testing.T) {
	t.Cleanup(func() {
		coreServerMu.Lock()
		coreServer = nil
		tunFlowAdmission = nil
		coreServerMu.Unlock()
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	var accepted atomic.Int32
	doneAccept := make(chan struct{})
	go func() {
		defer close(doneAccept)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			_ = conn.Close()
		}
	}()

	cfg, err := json.Marshal(map[string]any{
		"inbounds": []any{
			map[string]any{
				"tag":      "tun-in",
				"protocol": "tun",
				"settings": map[string]any{"name": "libxray-test-tun", "mtu": 1500},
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
	t.Cleanup(func() { _ = server.Close() })

	var tunHandler *tun.Handler
	for _, h := range server.Inbound.ListHandlers(server.Ctx) {
		if th, ok := h.Proxy.(*tun.Handler); ok {
			tunHandler = th
			break
		}
	}
	if tunHandler == nil {
		t.Fatal("expected *tun.Handler in server.Inbound")
	}

	destAddr := listener.Addr().(*net.TCPAddr)
	dest := xnet.TCPDestination(xnet.IPAddress(destAddr.IP), xnet.Port(destAddr.Port))
	srcAddr := &net.TCPAddr{IP: net.IPv4(198, 18, 0, 1), Port: 49152}

	// 1. Pre-start registration: SetTunFlowAdmission before mounting on a new instance.
	var firstCalls atomic.Int32
	var gotSource, gotDest xnet.Destination
	SetTunFlowAdmission(func(source, destination xnet.Destination) bool {
		firstCalls.Add(1)
		gotSource = source
		gotDest = destination
		return false
	})

	coreServerMu.Lock()
	if tunFlowAdmission != nil {
		applyTunFlowAdmission(server, tunFlowAdmission)
	}
	coreServer = server
	coreServerMu.Unlock()

	deniedConn := newAdmissionTestConn(srcAddr, []byte("blocked"))
	tunHandler.HandleConnection(deniedConn, dest)
	if firstCalls.Load() != 1 {
		t.Fatalf("first callback calls = %d, want 1", firstCalls.Load())
	}
	if gotSource != xnet.DestinationFromAddr(srcAddr) || gotDest != dest {
		t.Fatalf("callback got (%v, %v), want (%v, %v)", gotSource, gotDest, xnet.DestinationFromAddr(srcAddr), dest)
	}
	if deniedConn.closed.Load() != 1 {
		t.Fatalf("denied conn closed %d times, want 1", deniedConn.closed.Load())
	}
	if accepted.Load() != 0 {
		t.Fatalf("denied flow reached outbound listener (%d accepts)", accepted.Load())
	}

	// 2. Live replacement while coreServer is active.
	var secondCalls atomic.Int32
	SetTunFlowAdmission(func(source, destination xnet.Destination) bool {
		secondCalls.Add(1)
		return true
	})

	allowedConn := newAdmissionTestConn(srcAddr, []byte("ok"))
	tunHandler.HandleConnection(allowedConn, dest)
	if firstCalls.Load() != 1 {
		t.Fatalf("stale callback still invoked: calls = %d, want 1", firstCalls.Load())
	}
	if secondCalls.Load() != 1 {
		t.Fatalf("replacement callback calls = %d, want 1", secondCalls.Load())
	}
	if allowedConn.closed.Load() != 1 {
		t.Fatalf("allowed conn closed %d times, want 1", allowedConn.closed.Load())
	}
	if accepted.Load() != 1 {
		t.Fatalf("allowed flow accepted = %d, want 1", accepted.Load())
	}

	// 3. Live clear with SetTunFlowAdmission(nil) restores default pass-through.
	SetTunFlowAdmission(nil)
	passThroughConn := newAdmissionTestConn(srcAddr, []byte("pass"))
	tunHandler.HandleConnection(passThroughConn, dest)
	if secondCalls.Load() != 1 {
		t.Fatalf("cleared callback still invoked: calls = %d, want 1", secondCalls.Load())
	}
	if accepted.Load() != 2 {
		t.Fatalf("pass-through flow accepted = %d, want 2", accepted.Load())
	}

	_ = listener.Close()
	<-doneAccept
}
