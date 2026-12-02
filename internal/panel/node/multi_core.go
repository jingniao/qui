package node

import (
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

func CoreNameValid(name string) bool { return desiredstate.KnownCore(name) }

var ErrNoUserCore = errors.New("no_user_core: node has no enabled user core")

// CoreOptional distinguishes a confirmed empty user-core inventory from an
// unknown legacy report. Legacy Agents keep their existing admission rules.
func CoreOptional(c *pb.Capabilities) bool {
	if !c.GetCoreOptionalSupported() {
		return false
	}
	for _, core := range EnabledCores(c) {
		if desiredstate.CarriesUsers(core.GetName()) {
			return false
		}
	}
	return true
}

// EnabledCores models legacy reports without inventing observations.
func EnabledCores(c *pb.Capabilities) []*pb.CoreCapability {
	if c == nil {
		return nil
	}
	if c.MultiCoreSupported || c.CoreOptionalSupported {
		return c.Cores
	}
	if c.CoreName == "" {
		return nil
	}
	return []*pb.CoreCapability{{Name: c.CoreName, Version: c.CoreVersion, Protocols: c.Protocols, SingboxUserStats: c.SingboxUserStats, ForwardInboundSupported: c.ForwardInboundSupported, DeviceGateSupported: c.DeviceGateSupported, ObservationContractVersion: c.ObservationContractVersion, ServerSettingsContractVersion: c.ServerSettingsContractVersion, ServerSettingsCombinations: c.ServerSettingsCombinations, TlsCertificateFilesSupported: c.TlsCertificateFilesSupported, DomainKeywordSupported: c.DomainKeywordSupported, ExpandedPolicySupported: c.ExpandedPolicySupported, NativeRuleSetsSupported: c.NativeRuleSetsSupported, InboundEgressSourceSupported: c.InboundEgressSourceSupported, OutboundSourceSupported: c.OutboundSourceSupported, EgressListSupported: c.EgressListSupported, InboundEgressListSupported: c.InboundEgressListSupported}}
}
func SelectedCore(c *pb.Capabilities, name string) *pb.CoreCapability {
	if c == nil {
		return nil
	}
	if name == "" {
		name = c.CoreName
	}
	for _, core := range EnabledCores(c) {
		if core != nil && core.Name == name {
			return core
		}
	}
	return nil
}

func AnyGateSupported(c *pb.Capabilities) bool {
	for _, core := range EnabledCores(c) {
		if core.DeviceGateSupported {
			return true
		}
	}
	return false
}

// A report may carry one named core without the multi-core flag: that is the
// shape an Agent produces when it only decorates its scalar capabilities, so it
// stays a one-core node and must not be rejected. Two cores or a contradictory
// primary are refused.
func validateMultiCapabilities(c *pb.Capabilities) error {
	if err := validateSettingsContract(c.ServerSettingsContractVersion, c.ServerSettingsCombinations); err != nil {
		return err
	}
	if len(c.Cores) > 4 || len(c.Cores) > 1 && !c.MultiCoreSupported {
		return errors.New("invalid multi-core capabilities")
	}
	seen := map[string]bool{}
	for _, core := range c.Cores {
		if core == nil || !CoreNameValid(core.Name) || seen[core.Name] || len(core.Version) > 64 || len(core.Protocols) > 16 {
			return errors.New("invalid core capability")
		}
		seen[core.Name] = true
		legacy := &pb.Capabilities{CoreName: core.Name, CoreVersion: core.Version, Protocols: core.Protocols}
		if err := validateSettingsContract(core.ServerSettingsContractVersion, core.ServerSettingsCombinations); err != nil {
			return err
		}
		if err := validateMessage("node", &pb.AgentMessage{NodeId: "node", Sequence: 1, MessageId: "validate", Timestamp: timestamppb.Now(), Payload: &pb.AgentMessage_Capabilities{Capabilities: legacy}}); err != nil {
			return err
		}
	}
	if c.CoreOptionalSupported {
		if c.CoreName != "" && (!seen[c.CoreName] || !desiredstate.CarriesUsers(c.CoreName)) {
			return errors.New("primary core must be an enabled user core")
		}
		if c.CoreName == "" && !CoreOptional(c) {
			return errors.New("primary core missing")
		}
	} else if c.MultiCoreSupported && (!seen[c.CoreName] || len(c.Cores) == 0) {
		return errors.New("primary core missing")
	}
	if !c.MultiCoreSupported && len(c.Cores) == 1 && c.CoreName != "" && c.Cores[0].Name != c.CoreName {
		return errors.New("core list contradicts the primary")
	}
	return nil
}

func validateCoreStatuses(cores []*pb.CoreStatus) error {
	if len(cores) > 4 {
		return errors.New("too many core statuses")
	}
	seen := map[string]bool{}
	for _, c := range cores {
		if c == nil || !CoreNameValid(c.Name) || seen[c.Name] {
			return errors.New("invalid core status")
		}
		seen[c.Name] = true
		if !validCoreError(c.Error) {
			return errors.New("invalid core error")
		}
		if c.Error != "" && c.Healthy {
			return errors.New("inconsistent core health")
		}
		if c.StartedAt != nil && c.StartedAt.CheckValid() != nil {
			return errors.New("invalid core start")
		}
		if err := validateTrafficSourceStatus(c.TrafficSourceStatus); err != nil {
			return err
		}
		if err := validateGuardTargets(c.Name, c.GuardTargets); err != nil {
			return err
		}
	}
	return nil
}
func validateRemoveResult(r *pb.RemoveCoreResult) error {
	if r.Id == "" || len(r.Id) > 128 || !CoreNameValid(r.Component) || r.Revision < 1 {
		return errors.New("invalid remove result")
	}
	if len(r.Code) > 128 || r.Code == "" || r.Success != (r.Code == "success") {
		return errors.New("invalid remove result code")
	}
	return nil
}

// DeviceGateUDPUnsupported reports whether a gated user's UDP on an inbound of
// this protocol, served by this core, escapes the device limit. Measured with
// the real cores (docs/archive/v1.1-progress.md, L8): Xray SOCKS5 UDP carries no user
// identity; sing-box SOCKS5 UDP cannot be tied to the user, and sing-box
// Shadowsocks, Hysteria2 and TUIC recreate a closed UDP session for the same
// user on the next datagram. TCP on these inbounds is still limited.
func DeviceGateUDPUnsupported(core, protocol string) bool {
	switch core {
	case "xray":
		return protocol == "socks5"
	case "sing-box":
		return protocol == "socks5" || protocol == "shadowsocks" || protocol == "hysteria2" || protocol == "tuic"
	}
	return false
}

// DeviceGateCoverage is how far the device limit reaches on an inbound: "full",
// "tcp_only" (UDP is not limited, see DeviceGateUDPUnsupported) or "none"
// (the core cannot gate, or the inbound has no user identity).
func DeviceGateCoverage(core *pb.CoreCapability, protocol string) string {
	switch {
	case core == nil || !core.DeviceGateSupported || protocol == "wireguard" || protocol == "forward":
		return "none"
	case DeviceGateUDPUnsupported(core.Name, protocol):
		return "tcp_only"
	}
	return "full"
}

// validCoreError lists the health codes an Agent reports for a node or a core.
// core_lifecycle_unconfirmed is sent while a stopped child's exit is unproven,
// exactly when the Owner most needs the node to stay connected.
func validCoreError(code string) bool {
	return code == "" || code == "core_unhealthy" || code == "accounting_interrupted" || code == "core_lifecycle_unconfirmed"
}

// validateGuardTargets bounds the Nginx guard's upstream probe report. Only the
// nginx core status carries it.
func validateGuardTargets(core string, targets []*pb.GuardTargetStatus) error {
	if len(targets) == 0 {
		return nil
	}
	if core != desiredstate.CoreNginx || len(targets) > 64 {
		return errors.New("invalid guard targets")
	}
	for _, target := range targets {
		if target == nil || len(target.ServerName) > 255 || len(target.Target) > 255 || len(target.LastError) > 256 || target.CheckedAt != nil && target.CheckedAt.CheckValid() != nil {
			return errors.New("invalid guard target")
		}
	}
	return nil
}
