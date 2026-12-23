package xray

import (
	"errors"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/xtls/libxray/memory"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
	"github.com/xtls/xray-core/proxy/tun"
)

var (
	coreServerMu     sync.Mutex
	coreServer       *core.Instance
	tunFlowAdmission tun.FlowAdmission
)

var ErrAlreadyRunning = errors.New("xray is already running")

func newXrayInstance(xrayJSON string) (*core.Instance, error) {
	config, err := core.LoadConfig("json", strings.NewReader(xrayJSON))
	if err != nil {
		return nil, err
	}

	server, err := core.New(config)
	if err != nil {
		return nil, err
	}

	return server, nil
}

func applyTunFlowAdmission(server *core.Instance, admit tun.FlowAdmission) {
	if server == nil || server.Inbound == nil {
		return
	}
	for _, handler := range server.Inbound.ListHandlers(server.Ctx) {
		if tunHandler, ok := handler.Proxy.(*tun.Handler); ok {
			tunHandler.SetFlowAdmission(admit)
		}
	}
}

// SetTunFlowAdmission sets the admission callback for incoming TUN flows.
// Pass nil to clear it. The callback is applied to every TUN inbound handler
// before Start on future RunXray calls and updated immediately on any
// currently running managed instance.
func SetTunFlowAdmission(admit tun.FlowAdmission) {
	coreServerMu.Lock()
	defer coreServerMu.Unlock()
	tunFlowAdmission = admit
	applyTunFlowAdmission(coreServer, admit)
}

// Run Xray instance.
// xrayJSON is the serialized Xray JSON configuration.
func RunXray(xrayJSON string) error {
	coreServerMu.Lock()
	defer coreServerMu.Unlock()
	if coreServer != nil {
		return ErrAlreadyRunning
	}
	memory.InitForceFree()
	server, err := newXrayInstance(xrayJSON)
	if err != nil {
		return err
	}
	if tunFlowAdmission != nil {
		applyTunFlowAdmission(server, tunFlowAdmission)
	}
	// The config env was applied while building; nothing dials before Start.
	enableConnTrackingFromEnv()
	if err = server.Start(); err != nil {
		_ = server.Close()
		return err
	}
	coreServer = server

	debug.FreeOSMemory()
	return nil
}

// Get Xray State
func GetXrayState() bool {
	coreServerMu.Lock()
	defer coreServerMu.Unlock()
	return coreServer != nil && coreServer.IsRunning()
}

// Stop Xray instance.
func StopXray() error {
	coreServerMu.Lock()
	defer coreServerMu.Unlock()
	if coreServer != nil {
		err := coreServer.Close()
		coreServer = nil
		if err != nil {
			return err
		}
	}
	return nil
}

// Xray's version
func XrayVersion() string {
	return core.Version()
}
