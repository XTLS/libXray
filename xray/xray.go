package xray

import (
	"context"
	"errors"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/xtls/libxray/memory"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
)

var (
	coreServerMu sync.Mutex
	coreServer   *core.Instance
)

var ErrAlreadyRunning = errors.New("xray is already running")

func newXrayInstance(ctx context.Context, xrayJSON string) (*core.Instance, error) {
	config, err := core.LoadConfig("json", strings.NewReader(xrayJSON))
	if err != nil {
		return nil, err
	}

	server, err := core.NewWithContext(ctx, config)
	if err != nil {
		return nil, err
	}

	return server, nil
}

// Run Xray instance.
// xrayJSON is the serialized Xray JSON configuration.
func RunXray(xrayJSON string) error {
	return RunXrayWithContext(context.Background(), xrayJSON)
}

// RunXrayWithContext starts the managed instance with instance-specific options.
func RunXrayWithContext(ctx context.Context, xrayJSON string) error {
	coreServerMu.Lock()
	defer coreServerMu.Unlock()
	if coreServer != nil {
		return ErrAlreadyRunning
	}
	memory.InitForceFree()
	server, err := newXrayInstance(ctx, xrayJSON)
	if err != nil {
		return err
	}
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
