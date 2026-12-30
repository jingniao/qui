package node

import (
	"errors"
	"fmt"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

var ErrInboundEgressUnsupported = errors.New("inbound_egress_unsupported")
var ErrInboundEgressUnsupportedCore = errors.New("inbound_egress_unsupported_core")
var ErrInboundEgressListUnsupported = errors.New("inbound_egress_list_unsupported")
var ErrInboundEgressListUnsupportedCore = errors.New("inbound_egress_list_unsupported_core")

var ErrOutboundSourceUnsupported = errors.New("outbound_source_unsupported")
var ErrHostSourceExemptUnsupported = errors.New("host_source_exempt_unsupported")

var ErrEgressListUnsupported = errors.New("egress_list_unsupported")
var ErrEgressListUnsupportedCore = errors.New("egress_list_unsupported_core")
var ErrHostSourceListUnsupported = errors.New("host_source_list_unsupported")
var ErrEgressListXrayConflict = desiredstate.ErrEgressListXrayConflict

// CapabilityError is a refusal the API answers with its own code and a Chinese
// message; errors.Is matches the sentinel it wraps.
type CapabilityError struct {
	Err     error
	Message string
}

func (e *CapabilityError) Error() string { return e.Message }
func (e *CapabilityError) Unwrap() error { return e.Err }

// Code is the API error code, the sentinel's text.
func (e *CapabilityError) Code() string { return e.Err.Error() }

func hasEnabledCore(c *pb.Capabilities, name string) bool {
	for _, core := range EnabledCores(c) {
		if core != nil && core.Name == name {
			return true
		}
	}
	return false
}

// requireEgressListSupport checks the Agent and host-network helper capabilities
// required by node and server egress destination lists.
func requireEgressListSupport(network *desiredstate.Network, c *pb.Capabilities, name string) error {
	if network == nil {
		return nil
	}
	if network.OutboundListed() {
		cores := EnabledCores(c)
		for _, core := range cores {
			if core != nil && core.Name == desiredstate.CoreGost {
				return &CapabilityError{Err: ErrEgressListUnsupportedCore, Message: "GOST 核心不支持按名单选择出口 IP"}
			}
		}
		userCores := 0
		for _, core := range cores {
			if core != nil && (core.Name == desiredstate.CoreXray || core.Name == desiredstate.CoreSingBox) {
				userCores++
				if !core.EgressListSupported {
					return &CapabilityError{Err: ErrEgressListUnsupported, Message: fmt.Sprintf("服务器「%s」的 Agent 不支持按名单选择出口 IP，请先升级 Agent", name)}
				}
			}
		}
		if userCores == 0 {
			return &CapabilityError{Err: ErrEgressListUnsupported, Message: fmt.Sprintf("服务器「%s」的 Agent 不支持按名单选择出口 IP，请先升级 Agent", name)}
		}
	}
	if network.HostListed() && !c.GetHostSourceListSupported() {
		return &CapabilityError{Err: ErrHostSourceListUnsupported, Message: fmt.Sprintf("服务器「%s」的主机网络 helper 不支持整台服务器名单，请在该服务器上运行一次 qui-update --component agent", name)}
	}
	return nil
}

// RequireOutboundSourceSupport refuses per-outbound source bindings an enabled
// Xray/sing-box core cannot render (GOST renders no outbound), extra host
// exemptions the server's host-network helper cannot apply, and egress
// destination list modes the node's cores or host-network helper do not support.
func RequireOutboundSourceSupport(state desiredstate.State, c *pb.Capabilities, name string) error {
	if name == "" {
		name = state.NodeID
	}
	for _, in := range state.Inbounds {
		if in.EgressSourceIP == "" {
			continue
		}
		core := SelectedCore(c, in.Core)
		if in.EgressListed() && (in.Core == desiredstate.CoreGost || core != nil && core.Name == desiredstate.CoreGost) {
			return &CapabilityError{Err: ErrInboundEgressListUnsupportedCore, Message: "GOST 入站不支持出口名单"}
		}
		if in.Core == desiredstate.CoreGost || core != nil && core.Name == desiredstate.CoreGost {
			return &CapabilityError{Err: ErrInboundEgressUnsupportedCore, Message: "GOST 入站不支持指定出口 IP"}
		}
		if core == nil || !core.InboundEgressSourceSupported {
			return &CapabilityError{Err: ErrInboundEgressUnsupported, Message: "该入站核心未上报出口 IP 能力，请升级 Agent"}
		}
		if !in.EgressListed() {
			continue
		}
		if !core.InboundEgressListSupported {
			return &CapabilityError{Err: ErrInboundEgressListUnsupported, Message: "该入站核心不支持出口名单，请升级 Agent"}
		}
		// Selected connections pass a server-wide enforced source by mark, which
		// the helper supports together with the server host list.
		if state.Network != nil && (state.Network.HostSourceIPv4 != "" || state.Network.HostSourceIPv6 != "") && !c.GetHostSourceListSupported() {
			return &CapabilityError{Err: ErrHostSourceListUnsupported, Message: fmt.Sprintf("服务器「%s」的主机网络 helper 不支持整台服务器名单，请在该服务器上运行一次 qui-update --component agent", name)}
		}
	}
	for _, out := range state.Outbounds {
		if !out.Enabled || (out.SourceIP == "" && out.SourceInterface == "") {
			continue
		}
		for _, core := range EnabledCores(c) {
			if (core.Name == desiredstate.CoreXray || core.Name == desiredstate.CoreSingBox) && !core.OutboundSourceSupported {
				return &CapabilityError{Err: ErrOutboundSourceUnsupported, Message: fmt.Sprintf("服务器「%s」的 Agent 不支持按出站指定源 IP，请先升级 Agent", name)}
			}
		}
	}
	v4, v6 := desiredstate.ExtraHostExemptions(state)
	if len(v4) > 16 || len(v6) > 16 {
		return errors.New("host_source_exempt_limit: extra source exemptions exceed 16 per family")
	}
	if len(v4)+len(v6) > 0 && !c.GetHostSourceExtraExemptSupported() {
		return &CapabilityError{Err: ErrHostSourceExemptUnsupported, Message: fmt.Sprintf("服务器「%s」的主机网络 helper 不支持单个出站指定源 IP 与整台服务器出口 IP 同时使用，请在该服务器上运行一次 qui-update --component agent", name)}
	}
	if err := requireEgressListSupport(state.Network, c, name); err != nil {
		return err
	}
	// A conflict is returned as is; the caller names the lists, policies and
	// entries involved (proxy.DescribeGateError).
	xrayInbounds := map[string]bool{}
	for _, in := range state.Inbounds {
		if in.Enabled && in.EgressListed() {
			if core := SelectedCore(c, in.Core); core != nil && core.Name == desiredstate.CoreXray {
				xrayInbounds[in.ID] = true
			}
		}
	}
	return desiredstate.EgressListXrayConflicts(state, hasEnabledCore(c, desiredstate.CoreXray), xrayInbounds)
}
