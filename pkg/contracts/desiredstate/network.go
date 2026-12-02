package desiredstate

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
)

// Network carries the outbound network settings of one node: the source address
// and interface the proxy core dials from, and the source addresses the whole
// server is forced to use. State.Network is nil for nodes that configure none
// of them, so their serialized state stays byte-identical to the states written
// before this feature existed.
type Network struct {
	OutboundSourceIP   string      `json:"outbound_source_ip,omitempty"`
	OutboundInterface  string      `json:"outbound_interface,omitempty"`
	HostSourceIPv4     string      `json:"host_source_ipv4,omitempty"`
	HostSourceIPv6     string      `json:"host_source_ipv6,omitempty"`
	OutboundSourceMode string      `json:"outbound_source_mode,omitempty"`
	OutboundSourceList *EgressList `json:"outbound_source_list,omitempty"`
	HostSourceMode     string      `json:"host_source_mode,omitempty"`
	HostSourceList     *EgressList `json:"host_source_list,omitempty"`
}

// interfaceNamePattern is the Linux interface name grammar (IFNAMSIZ-1 bytes).
var interfaceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)

// Empty reports whether nothing is configured. An empty Network serializes as
// if the state carried no network field at all.
func (n Network) Empty() bool {
	return n.OutboundSourceIP == "" &&
		n.OutboundInterface == "" &&
		n.HostSourceIPv4 == "" &&
		n.HostSourceIPv6 == "" &&
		n.OutboundSourceMode == "" &&
		n.OutboundSourceList == nil &&
		n.HostSourceMode == "" &&
		n.HostSourceList == nil
}

// OutboundListed reports whether the node's core outbound source applies only
// to destinations selected by OutboundSourceList.
func (n Network) OutboundListed() bool {
	return n.OutboundSourceMode != EgressModeAll
}

// HostListed reports whether the server's enforced host source applies only to
// destinations selected by HostSourceList.
func (n Network) HostListed() bool {
	return n.HostSourceMode != EgressModeAll
}

// NetworkOrNil returns the settings only when at least one value is configured.
// Every state builder uses it, so a node that does not use the feature keeps
// the previous serialized bytes and an older Agent never sees the field.
func NetworkOrNil(n Network) *Network {
	if n.Empty() {
		return nil
	}
	return &n
}

// OutboundNetwork is the source binding one outbound dials from (v1.5.5 item
// 17): its own source IP and interface, each falling back to the node's core
// outbound settings unless the node uses a destination list for core outbound
// traffic. Host-network outbounds leave both bindings to the OS. An unknown ID
// (an internal outbound) gets the node's core settings only in all-traffic
// mode.
func (s State) OutboundNetwork(id string) Network {
	var network Network
	if s.Network != nil && !s.Network.OutboundListed() {
		network = *s.Network
	}
	for _, outbound := range s.Outbounds {
		if outbound.ID != id {
			continue
		}
		if outbound.UseHostNetwork {
			network.OutboundSourceIP = ""
			network.OutboundInterface = ""
			break
		}
		if outbound.SourceIP != "" {
			network.OutboundSourceIP = outbound.SourceIP
		}
		if outbound.SourceInterface != "" {
			network.OutboundInterface = outbound.SourceInterface
		}
		break
	}
	return network
}

// ListedDirectOutbounds returns the enabled direct outbounds that have neither
// host-network mode nor an explicit source binding, in their State.Outbounds
// order. In outbound list mode, cores clone these outbounds to route listed
// traffic through the node's core source address.
func (s State) ListedDirectOutbounds() []string {
	var outbounds []string
	for _, outbound := range s.Outbounds {
		if outbound.Enabled && outbound.Protocol == "direct" && !outbound.UseHostNetwork && outbound.SourceIP == "" && outbound.SourceInterface == "" {
			outbounds = append(outbounds, outbound.ID)
		}
	}
	return outbounds
}

// EgressListed reports whether the inbound's egress source IP applies only to
// direct connections selected by its egress list.
func (in Inbound) EgressListed() bool {
	return in.EgressSourceMode != EgressModeAll
}

// InboundListedDirectOutbounds returns the direct outbounds an inbound egress
// list clones. Unlike ListedDirectOutbounds it keeps a direct outbound with its
// own source binding, because an inbound egress IP overrides that binding.
func (s State) InboundListedDirectOutbounds() []string {
	var outbounds []string
	for _, outbound := range s.Outbounds {
		if outbound.Enabled && outbound.Protocol == "direct" && !outbound.UseHostNetwork {
			outbounds = append(outbounds, outbound.ID)
		}
	}
	return outbounds
}

// HostNetworkOutbounds identifies enabled outbounds whose source is chosen by
// the host. An internal relay bound to one of these leaves the server
// immediately, without going through the server's ordinary user policies.
func (s State) HostNetworkOutbounds() map[string]bool {
	outbounds := make(map[string]bool)
	for _, outbound := range s.Outbounds {
		if outbound.Enabled && outbound.UseHostNetwork {
			outbounds[outbound.ID] = true
		}
	}
	return outbounds
}

// NeedsForcedEgress applies only when a host-network outbound may use a
// configured enforced source. Strict enforcement is unnecessary otherwise.
func (s State) NeedsForcedEgress() bool {
	if s.Network == nil || s.Network.HostSourceIPv4 == "" && s.Network.HostSourceIPv6 == "" {
		return false
	}
	for _, outbound := range s.Outbounds {
		if outbound.Enabled && outbound.UseHostNetwork {
			return true
		}
	}
	return false
}

// Baseline is the state every published configuration starts from: no users,
// inbounds or policies, only the built-in direct and block outbounds and the
// node's outbound network. Published as is (v1.5.5 item 11) it gives a node a
// first confirmed revision without starting any proxy core.
func Baseline(nodeID string, network *Network) State {
	return State{SchemaVersion: 1, Revision: 1, NodeID: nodeID, Logging: Logging{DomainOnly: true}, Users: []User{}, Credentials: []Credential{}, Inbounds: []Inbound{}, Outbounds: []Outbound{{ID: "direct", Protocol: "direct", Enabled: true}, {ID: "block", Protocol: "block", Enabled: true}}, OutboundGroups: []OutboundGroup{}, ProxyChains: []ProxyChain{}, Policies: []Policy{}, Network: network}
}

// Validate checks the permanent syntax of the settings. It never resolves an
// address or an interface: whether they exist is decided on the node when the
// configuration is applied.
func (n Network) Validate() error {
	if n.OutboundSourceIP != "" {
		if err := validateSourceIP(n.OutboundSourceIP, 0); err != nil {
			return errors.New("invalid outbound source IP")
		}
	}
	if n.HostSourceIPv4 != "" {
		if err := validateSourceIP(n.HostSourceIPv4, 4); err != nil {
			return errors.New("invalid host source IPv4")
		}
	}
	if n.HostSourceIPv6 != "" {
		if err := validateSourceIP(n.HostSourceIPv6, 6); err != nil {
			return errors.New("invalid host source IPv6")
		}
	}
	if n.OutboundInterface != "" && !interfaceNamePattern.MatchString(n.OutboundInterface) {
		return errors.New("invalid outbound interface")
	}
	if !validEgressMode(n.OutboundSourceMode) {
		return errors.New("invalid outbound source mode")
	}
	if n.OutboundListed() {
		if n.OutboundSourceIP == "" {
			return errors.New("outbound source list mode requires an outbound source IP")
		}
		if n.OutboundSourceList == nil || n.OutboundSourceList.Empty() {
			return errors.New("outbound source list mode requires a non-empty list")
		}
	} else if n.OutboundSourceList != nil {
		return errors.New("outbound source list requires a list mode")
	}
	if !validEgressMode(n.HostSourceMode) {
		return errors.New("invalid host source mode")
	}
	if n.HostListed() {
		if n.HostSourceIPv4 == "" && n.HostSourceIPv6 == "" {
			return errors.New("host source list mode requires a host source IP")
		}
		if n.HostSourceList == nil || n.HostSourceList.Empty() {
			return errors.New("host source list mode requires a non-empty list")
		}
	} else if n.HostSourceList != nil {
		return errors.New("host source list requires a list mode")
	}
	return nil
}

// validateSourceIP accepts a unicast host address of the requested family
// (0 means any family).
func validateSourceIP(value string, family int) error {
	ip := net.ParseIP(value)
	if ip == nil {
		return errors.New("address does not parse")
	}
	if family == 4 && ip.To4() == nil {
		return errors.New("address is not IPv4")
	}
	if family == 6 && ip.To4() != nil {
		return errors.New("address is not IPv6")
	}
	// IsGlobalUnicast rejects the unspecified, loopback, multicast, link-local
	// and IPv4 broadcast addresses.
	if !ip.IsGlobalUnicast() {
		return errors.New("address is not a unicast host address")
	}
	return nil
}

// CanonicalEgressSource validates the API address and removes mapped IPv4 notation.
func CanonicalEgressSource(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	ip, err := netip.ParseAddr(value)
	if err != nil {
		return "", fmt.Errorf("invalid inbound egress source IP: %w", err)
	}
	ip = ip.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return "", errors.New("invalid inbound egress source IP: unicast host address required")
	}
	return ip.String(), nil
}
