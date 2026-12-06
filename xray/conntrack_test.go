package xray

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
)

func TestShouldClose(t *testing.T) {
	keep, err := parseKeepAddrs([]string{"192.168.1.20", "::ffff:198.51.100.7", "2001:db8::5", "fe80::1%en0"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		local string
		keep  map[netip.Addr]struct{}
		want  bool
	}{
		{"192.168.1.20", keep, false},
		{"198.51.100.7", keep, false}, // a mapped keep address matches its IPv4 form
		{"2001:db8::5", keep, false},
		{"fe80::1", keep, false}, // zones are ignored
		{"172.16.5.9", keep, true},
		{"2001:db8::6", keep, true},
		{"127.0.0.1", keep, false}, // loopback is always kept
		{"::1", nil, false},
		{"192.168.1.20", nil, true}, // no keep list closes everything else
	} {
		local := normalizeAddr(netip.MustParseAddr(c.local))
		if got := shouldClose(local, c.keep); got != c.want {
			t.Errorf("shouldClose(%s) = %v, want %v", c.local, got, c.want)
		}
	}
	if _, err := parseKeepAddrs([]string{"192.168.1.300"}); err == nil {
		t.Error("an invalid keep address must be rejected")
	}
	if _, err := ResetConnections([]string{"not-an-address"}); err == nil || errors.Is(err, ErrConnTrackDisabled) {
		t.Errorf("invalid input must be reported before the tracking state: %v", err)
	}
}

// loopbackPair returns the client end of a loopback TCP connection and a
// channel that reports how the server end's read ended.
func loopbackPair(t *testing.T) (*net.TCPConn, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	serverDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		_, err = io.Copy(io.Discard, conn)
		serverDone <- err
	}()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn.(*net.TCPConn), serverDone
}

// track records conn as if it had been dialed from local.
func track(tracker *connTracker, conn *net.TCPConn, local string) {
	tracker.mu.Lock()
	tracker.conns[&trackedConn{conn: weak.Make(conn), local: netip.MustParseAddr(local)}] = struct{}{}
	tracker.mu.Unlock()
}

func TestResetClosesConnectionsOutsideTheKeepList(t *testing.T) {
	tracker := newConnTracker()
	oldPath, oldServer := loopbackPair(t)
	newPath, _ := loopbackPair(t)
	track(tracker, oldPath, "192.168.1.20")
	track(tracker, newPath, "198.51.100.7")

	keep, _ := parseKeepAddrs([]string{"198.51.100.7"})
	if got := tracker.reset(keep); got != (ResetResult{Closed: 1, Kept: 1}) {
		t.Fatalf("reset = %+v", got)
	}
	if _, err := oldPath.Write([]byte("x")); err == nil {
		t.Fatal("the closed connection still writes")
	}
	select {
	case err := <-oldServer:
		// SO_LINGER 0 resets the connection instead of a normal close.
		if err == nil {
			t.Fatal("the peer saw a normal close instead of a reset")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the peer did not see the reset")
	}
	if _, err := newPath.Write([]byte("x")); err != nil {
		t.Fatalf("the kept connection was closed: %v", err)
	}
	if got := tracker.reset(keep); got != (ResetResult{Kept: 1}) {
		t.Fatalf("second reset = %+v; closed entries must be dropped", got)
	}
	if got := tracker.reset(nil); got != (ResetResult{Closed: 1}) {
		t.Fatalf("reset without a keep list = %+v", got)
	}
}

func TestResetDropsEntriesOfClosedConnections(t *testing.T) {
	tracker := newConnTracker()
	conn, _ := loopbackPair(t)
	track(tracker, conn, "192.168.1.20")
	_ = conn.Close()
	if got := tracker.reset(nil); got != (ResetResult{}) {
		t.Fatalf("reset = %+v", got)
	}
	if len(tracker.conns) != 0 {
		t.Fatalf("%d entries left", len(tracker.conns))
	}
}

func TestTrackerSweepsClosedConnections(t *testing.T) {
	tracker := newConnTracker()
	for range minSweepAt {
		conn, _ := loopbackPair(t)
		_ = conn.Close()
		tracker.mu.Lock()
		tracker.addLocked(conn)
		tracker.mu.Unlock()
	}
	if len(tracker.conns) != 0 || tracker.sweepAt != minSweepAt {
		t.Fatalf("entries=%d sweepAt=%d", len(tracker.conns), tracker.sweepAt)
	}
}

// fakeDialer connects to a loopback listener. Calls listed in block wait for
// their context instead.
type fakeDialer struct {
	addr    string
	calls   atomic.Int32
	block   map[int32]bool
	started chan int32
	onDial  func(call int32)
}

func newFakeDialer(t *testing.T) *fakeDialer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	return &fakeDialer{addr: listener.Addr().String(), started: make(chan int32, 8)}
}

func (d *fakeDialer) Dial(ctx context.Context, _ xnet.Address, dest xnet.Destination, _ *internet.SocketConfig) (xnet.Conn, error) {
	call := d.calls.Add(1)
	d.started <- call
	if dest.Network != xnet.Network_TCP {
		return nil, errors.New("udp")
	}
	if d.block[call] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	conn, err := net.Dial("tcp", d.addr)
	if err != nil {
		return nil, err
	}
	if d.onDial != nil {
		d.onDial(call)
	}
	return conn, nil
}

func (d *fakeDialer) DestIpAddress() net.IP { return nil }

var tcpDest = xnet.TCPDestination(xnet.ParseAddress("203.0.113.1"), 443)

func TestTrackingDialerRecordsTCPConnections(t *testing.T) {
	tracker := newConnTracker()
	dialer := &trackingDialer{SystemDialer: newFakeDialer(t), tracker: tracker}
	conn, err := dialer.Dial(context.Background(), nil, tcpDest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := conn.(*net.TCPConn); !ok {
		t.Fatalf("the dialer wrapped the connection: %T", conn)
	}
	if _, err := dialer.Dial(context.Background(), nil, xnet.UDPDestination(xnet.ParseAddress("203.0.113.1"), 53), nil); err == nil {
		t.Fatal("UDP must go to the wrapped dialer")
	}
	if len(tracker.conns) != 1 {
		t.Fatalf("%d tracked connections, want 1", len(tracker.conns))
	}
	// The fake dials over loopback, which a reset keeps.
	if got := tracker.reset(nil); got != (ResetResult{Kept: 1}) {
		t.Fatalf("reset = %+v", got)
	}
}

func TestResetCancelsADialInProgressAndRetriesIt(t *testing.T) {
	tracker := newConnTracker()
	fake := newFakeDialer(t)
	fake.block = map[int32]bool{1: true}
	dialer := &trackingDialer{SystemDialer: fake, tracker: tracker}
	type result struct {
		conn net.Conn
		err  error
	}
	done := make(chan result, 1)
	go func() {
		conn, err := dialer.Dial(context.Background(), nil, tcpDest, nil)
		done <- result{conn, err}
	}()
	<-fake.started
	if got := tracker.reset(nil); got != (ResetResult{Canceled: 1}) {
		t.Fatalf("reset = %+v", got)
	}
	r := <-done
	if r.err != nil || r.conn == nil {
		t.Fatalf("retried dial: %v", r.err)
	}
	if fake.calls.Load() != 2 || len(tracker.conns) != 1 || len(tracker.dials) != 0 {
		t.Fatalf("calls=%d conns=%d dials=%d", fake.calls.Load(), len(tracker.conns), len(tracker.dials))
	}
}

func TestADialIsRetriedOnlyOnce(t *testing.T) {
	tracker := newConnTracker()
	fake := newFakeDialer(t)
	fake.block = map[int32]bool{1: true, 2: true}
	dialer := &trackingDialer{SystemDialer: fake, tracker: tracker}
	done := make(chan error, 1)
	go func() {
		_, err := dialer.Dial(context.Background(), nil, tcpDest, nil)
		done <- err
	}()
	for range 2 {
		<-fake.started
		tracker.reset(nil)
	}
	if err := <-done; !errors.Is(err, errDialReset) {
		t.Fatalf("err = %v, want %v", err, errDialReset)
	}
}

func TestADialFinishedDuringAResetIsDroppedAndRetried(t *testing.T) {
	tracker := newConnTracker()
	var first sync.Once
	var dropped net.Conn
	fake := newFakeDialer(t)
	fake.onDial = func(call int32) {
		// The reset runs after the connect succeeded but before the dial returned.
		first.Do(func() { tracker.reset(nil) })
	}
	dialer := &trackingDialer{SystemDialer: &recordingDialer{SystemDialer: fake, last: &dropped}, tracker: tracker}
	conn, err := dialer.Dial(context.Background(), nil, tcpDest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls.Load() != 2 || conn == dropped {
		t.Fatalf("calls=%d; the connection from the canceled dial was returned", fake.calls.Load())
	}
	if _, err := dropped.Write([]byte("x")); err == nil {
		t.Fatal("the connection from the canceled dial was not closed")
	}
}

// recordingDialer remembers the first connection it returned.
type recordingDialer struct {
	internet.SystemDialer
	last *net.Conn
}

func (d *recordingDialer) Dial(ctx context.Context, src xnet.Address, dest xnet.Destination, sockopt *internet.SocketConfig) (xnet.Conn, error) {
	conn, err := d.SystemDialer.Dial(ctx, src, dest, sockopt)
	if *d.last == nil {
		*d.last = conn
	}
	return conn, err
}

func TestACanceledCallerContextIsNotRetried(t *testing.T) {
	tracker := newConnTracker()
	fake := newFakeDialer(t)
	fake.block = map[int32]bool{1: true}
	dialer := &trackingDialer{SystemDialer: fake, tracker: tracker}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := dialer.Dial(ctx, nil, tcpDest, nil)
		done <- err
	}()
	<-fake.started
	cancel()
	tracker.reset(nil)
	if err := <-done; !errors.Is(err, context.Canceled) || fake.calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, fake.calls.Load())
	}
}

func TestRunXrayEnablesConnTrackingFromConfigEnv(t *testing.T) {
	if err := StopXray(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ConnTrackEnv, "")
	if !connTrackOn.Load() {
		if _, err := ResetConnections(nil); !errors.Is(err, ErrConnTrackDisabled) {
			t.Fatalf("before opt-in: %v", err)
		}
		if err := RunXray(minimalConfig); err != nil {
			t.Fatal(err)
		}
		if err := StopXray(); err != nil {
			t.Fatal(err)
		}
		if connTrackOn.Load() {
			t.Fatal("tracking was enabled without the env key")
		}
	}
	config := `{"env":{"` + ConnTrackEnv + `":"true"},"log":{"loglevel":"none"},"outbounds":[{"protocol":"freedom"}]}`
	if err := RunXray(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = StopXray() })
	if !connTrackOn.Load() {
		t.Fatal("tracking was not enabled")
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	dest := xnet.TCPDestination(xnet.ParseAddress("127.0.0.1"), xnet.Port(port))
	conn, err := internet.DialSystem(context.Background(), dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	result, err := ResetConnections(nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Kept < 1 || result.Closed != 0 {
		t.Fatalf("reset = %+v; the system dialer's loopback connection must be tracked and kept", result)
	}
}
