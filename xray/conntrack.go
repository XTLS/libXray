package xray

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"weak"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"
)

// ConnTrackEnv is the Xray config env key that enables outbound connection
// tracking for ResetConnections. Xray-core applies the root env object while it
// builds the config, so RunXray sees the value before the instance starts.
const ConnTrackEnv = "libxray.conntrack"

var (
	ErrConnTrackDisabled = errors.New("connection tracking is disabled; set env " + ConnTrackEnv + "=true in the Xray config before runXray")
	errDialReset         = errors.New("dial canceled by resetConnections")
)

var (
	connTrackOnce sync.Once
	connTrackOn   atomic.Bool
	tracker       = newConnTracker()
)

// enableConnTrackingFromEnv installs the tracking system dialer when a managed
// instance starts with ConnTrackEnv set. It runs with coreServerMu held, after
// the config was built and before the instance starts, so no runXray, testXray
// or pingBatch call is running while the process-wide dialer is replaced.
// Dial goroutines of an earlier, closed instance are not excluded: an outbound
// of a stopped runXray or a finished pingBatch can still be retrying a dial, and
// the VLESS reverse monitor of a config checked by testXray starts dialing after
// the check. Hosts therefore enable tracking on the process's first runXray,
// before any testXray or pingBatch. Tracking then stays enabled for the life of
// the process.
func enableConnTrackingFromEnv() {
	if enabled, _ := strconv.ParseBool(os.Getenv(ConnTrackEnv)); !enabled {
		return
	}
	connTrackOnce.Do(func() {
		internet.UseAlternativeSystemDialer(&trackingDialer{
			SystemDialer: &internet.DefaultSystemDialer{},
			tracker:      tracker,
		})
		connTrackOn.Store(true)
	})
}

// ResetResult counts what one ResetConnections call did.
type ResetResult struct {
	Closed   int
	Kept     int
	Canceled int
}

// ResetConnections closes tracked outbound TCP connections whose local address
// is not in keepLocalAddrs; with an empty list it closes all of them. Loopback
// connections are always kept. TCP dials still in progress are canceled and
// retried once. Closing sets SO_LINGER to 0, so the socket is released at once
// even when its network is gone. Transports on top of a closed connection fail
// and dial again on the next request.
func ResetConnections(keepLocalAddrs []string) (ResetResult, error) {
	keep, err := parseKeepAddrs(keepLocalAddrs)
	if err != nil {
		return ResetResult{}, err
	}
	if !connTrackOn.Load() {
		return ResetResult{}, ErrConnTrackDisabled
	}
	return tracker.reset(keep), nil
}

func parseKeepAddrs(values []string) (map[netip.Addr]struct{}, error) {
	keep := make(map[netip.Addr]struct{}, len(values))
	for _, value := range values {
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return nil, errors.New("invalid address in keepLocalAddrs: " + value)
		}
		keep[normalizeAddr(addr)] = struct{}{}
	}
	return keep, nil
}

func normalizeAddr(addr netip.Addr) netip.Addr {
	return addr.Unmap().WithZone("")
}

// shouldClose is the keep/close rule for one connection's local address.
func shouldClose(local netip.Addr, keep map[netip.Addr]struct{}) bool {
	if local.IsLoopback() {
		return false
	}
	_, kept := keep[local]
	return !kept
}

// trackingDialer records the TCP connections made by the wrapped system dialer.
// It returns them unwrapped, because transports assert *net.TCPConn.
type trackingDialer struct {
	internet.SystemDialer
	tracker *connTracker
}

func (d *trackingDialer) Dial(ctx context.Context, src xnet.Address, dest xnet.Destination, sockopt *internet.SocketConfig) (xnet.Conn, error) {
	if dest.Network != xnet.Network_TCP {
		return d.SystemDialer.Dial(ctx, src, dest, sockopt)
	}
	for attempt := 0; ; attempt++ {
		dialCtx, cancel := context.WithCancel(ctx)
		dial := d.tracker.startDial(cancel)
		conn, err := d.SystemDialer.Dial(dialCtx, src, dest, sockopt)
		canceled := d.tracker.finishDial(dial, conn)
		cancel()
		if !canceled {
			return conn, err
		}
		// A reset ran during the dial, which may have used the previous
		// network. Drop any result and dial once more on the current one.
		if conn != nil {
			_ = conn.Close()
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if attempt > 0 {
			return nil, errDialReset
		}
	}
}

type trackedConn struct {
	conn  weak.Pointer[net.TCPConn]
	local netip.Addr
}

// open returns the connection while it is still referenced and not closed.
func (c *trackedConn) open() *net.TCPConn {
	conn := c.conn.Value()
	if conn == nil {
		return nil
	}
	raw, err := conn.SyscallConn()
	if err != nil || raw.Control(func(uintptr) {}) != nil {
		return nil
	}
	return conn
}

type pendingDial struct {
	cancel   context.CancelFunc
	canceled bool
}

// connTracker holds weak references, so it never keeps a connection alive.
// Entries of collected or closed connections are swept when the set doubles.
type connTracker struct {
	mu      sync.Mutex
	conns   map[*trackedConn]struct{}
	dials   map[*pendingDial]struct{}
	sweepAt int
}

const minSweepAt = 64

func newConnTracker() *connTracker {
	return &connTracker{
		conns:   map[*trackedConn]struct{}{},
		dials:   map[*pendingDial]struct{}{},
		sweepAt: minSweepAt,
	}
}

func (t *connTracker) startDial(cancel context.CancelFunc) *pendingDial {
	dial := &pendingDial{cancel: cancel}
	t.mu.Lock()
	t.dials[dial] = struct{}{}
	t.mu.Unlock()
	return dial
}

// finishDial ends a dial and, unless a reset canceled it, records the new TCP
// connection in the same critical section, so a reset sees either the dial or
// the connection.
func (t *connTracker) finishDial(dial *pendingDial, conn net.Conn) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.dials, dial)
	if dial.canceled {
		return true
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		t.addLocked(tcp)
	}
	return false
}

func (t *connTracker) addLocked(conn *net.TCPConn) {
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return
	}
	addr, ok := netip.AddrFromSlice(local.IP)
	if !ok {
		return
	}
	t.conns[&trackedConn{conn: weak.Make(conn), local: normalizeAddr(addr)}] = struct{}{}
	if len(t.conns) < t.sweepAt {
		return
	}
	for entry := range t.conns {
		if entry.open() == nil {
			delete(t.conns, entry)
		}
	}
	t.sweepAt = max(minSweepAt, 2*len(t.conns))
}

func (t *connTracker) reset(keep map[netip.Addr]struct{}) ResetResult {
	var result ResetResult
	t.mu.Lock()
	for dial := range t.dials {
		if !dial.canceled {
			dial.canceled = true
			dial.cancel()
			result.Canceled++
		}
	}
	entries := make([]*trackedConn, 0, len(t.conns))
	for entry := range t.conns {
		entries = append(entries, entry)
	}
	t.mu.Unlock()

	done := make([]*trackedConn, 0, len(entries))
	for _, entry := range entries {
		conn := entry.open()
		switch {
		case conn == nil:
			done = append(done, entry)
		case !shouldClose(entry.local, keep):
			result.Kept++
		default:
			_ = conn.SetLinger(0)
			_ = conn.Close()
			done = append(done, entry)
			result.Closed++
		}
	}
	t.mu.Lock()
	for _, entry := range done {
		delete(t.conns, entry)
	}
	t.mu.Unlock()
	return result
}
