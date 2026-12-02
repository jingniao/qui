package desiredstate

import (
	"net"
	"slices"
)

// ExtraHostExemptions returns canonical source addresses requiring host exemptions.
func ExtraHostExemptions(state State) (v4, v6 []string) {
	if state.Network == nil {
		return
	}
	network := state.Network
	var nodeSource net.IP
	if !network.OutboundListed() {
		nodeSource = net.ParseIP(network.OutboundSourceIP)
	}
	for _, family := range []int{4, 6} {
		forced := network.HostSourceIPv4
		if family == 6 {
			forced = network.HostSourceIPv6
		}
		if forced == "" {
			continue
		}
		forcedIP := net.ParseIP(forced)
		addresses := map[string]bool{}
		for _, outbound := range state.Outbounds {
			if !outbound.Enabled {
				continue
			}
			ip := net.ParseIP(state.OutboundNetwork(outbound.ID).OutboundSourceIP)
			if ip == nil || (ip.To4() != nil) != (family == 4) || (nodeSource != nil && ip.Equal(nodeSource)) || ip.Equal(forcedIP) {
				continue
			}
			addresses[ip.String()] = true
		}
		for _, inbound := range state.Inbounds {
			// A listed inbound's selected connections carry ListEgressMark and
			// pass the enforcement by mark, not by source address.
			if !inbound.Enabled || inbound.EgressSourceIP == "" || inbound.EgressListed() {
				continue
			}
			ip := net.ParseIP(inbound.EgressSourceIP)
			if ip != nil && (ip.To4() != nil) == (family == 4) && (nodeSource == nil || !ip.Equal(nodeSource)) && !ip.Equal(forcedIP) {
				addresses[ip.String()] = true
			}
		}
		var extra []string
		for address := range addresses {
			extra = append(extra, address)
		}
		slices.Sort(extra)
		if family == 4 {
			v4 = extra
		} else {
			v6 = extra
		}
	}
	return
}
