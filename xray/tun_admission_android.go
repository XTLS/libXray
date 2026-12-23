//go:build android

package xray

import "github.com/xtls/xray-core/proxy/tun"

// SetTunFlowAdmission sets the admission callback for incoming TUN flows.
// Pass nil to clear it. The callback is applied to every TUN inbound handler
// before Start on future RunXray calls and updated immediately on any
// currently running managed instance.
func SetTunFlowAdmission(admit tun.FlowAdmission) {
	setTunFlowAdmission(admit)
}
