package proxy

import (
	"context"
	"errors"
	"fmt"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/user"
	"proxycontrol/pkg/contracts/desiredstate"
)

type AccessReader interface {
	AccessForGroups(context.Context, []string, map[string]string) ([]user.Access, error)
}

// ErrPublicationAllocationNeeded means a read-only preview found a resource
// that a real publication needs to allocate or update.
var ErrPublicationAllocationNeeded = errors.New("publication requires a new or updated allocation")

func snapshotList[T any](read func(int, int) ([]T, int, error)) ([]T, error) {
	all := []T{}
	expectedTotal := -1
	for page := 1; ; page++ {
		items, total, err := read(page, 100)
		if err != nil {
			return nil, err
		}
		if expectedTotal == -1 {
			expectedTotal = total
		} else if total != expectedTotal {
			return nil, errors.New("proxy configuration changed while creating snapshot; retry")
		}
		all = append(all, items...)
		if len(all) == total {
			return all, nil
		}
		if len(items) == 0 || len(all) > total {
			return nil, errors.New("inconsistent proxy configuration pagination")
		}
	}
}

// NodeSnapshot pairs one node's rendered configuration with the inbound intent
// that belongs to it: the IDs of the inbounds the Owner had enabled before the
// renderer disabled the ones no user credential reaches. The chain and relay
// planners return one per node, so a batch revision records exactly the intent a
// single-node publication records.
type NodeSnapshot struct {
	State         desiredstate.State
	InboundIntent []string
	// Set when this state modifies an already applied configuration. Reject
	// the batch if another revision applied before the batch started.
	ExpectedPreviousRevision *int64
	// ExpandedOnly marks a node a drawing captured only because a relay
	// relationship reaches it, not because the drawing itself touches it. A
	// publication may leave such a node alone when it already runs exactly this
	// configuration; a node the drawing touches is always published.
	ExpandedOnly bool
}

// Snapshot renders the node's configuration.
func (s *Service) Snapshot(ctx context.Context, nodeID string, users AccessReader) (desiredstate.State, error) {
	state, _, err := s.SnapshotIntent(ctx, nodeID, users)
	return state, err
}

// SnapshotIntent renders the node's configuration and reports the inbound IDs
// the business data has enabled on the node, before the renderer disables an
// inbound that no user credential reaches. The Deployment module stores that set
// as the revision's inbound intent, so an automatic quota revision can tell an
// inbound the Owner disabled from one that merely has no users at the moment.
func (s *Service) SnapshotIntent(ctx context.Context, nodeID string, users AccessReader) (desiredstate.State, []string, error) {
	return s.snapshotIntent(ctx, nodeID, users, nil, false)
}

func (s *Service) snapshotIntent(ctx context.Context, nodeID string, users AccessReader, relayTargets map[string]string, preview bool) (desiredstate.State, []string, error) {
	enabled := []string{}
	n, err := s.Nodes.Get(ctx, nodeID)
	if err != nil || !n.Enabled {
		return desiredstate.State{}, nil, errors.New("node unavailable")
	}
	groups, err := s.Nodes.SubscriptionGroups(ctx, nodeID, relayTargets)
	if err != nil {
		return desiredstate.State{}, nil, err
	}
	access, err := users.AccessForGroups(ctx, groups, relayTargets)
	if err != nil {
		return desiredstate.State{}, nil, err
	}
	inbounds, err := snapshotList(func(page, size int) ([]Inbound, int, error) {
		return s.Repository.Inbounds(ctx, nodeID, page, size, true)
	})
	if err != nil {
		return desiredstate.State{}, nil, err
	}
	outbounds, err := snapshotList(func(page, size int) ([]Outbound, int, error) {
		return s.Repository.Outbounds(ctx, nodeID, page, size, true)
	})
	if err != nil {
		return desiredstate.State{}, nil, err
	}
	// The node's outbound network settings travel with every published state;
	// a node that configures none keeps the field absent.
	state := desiredstate.Baseline(nodeID, desiredstate.NetworkOrNil(desiredstate.Network{OutboundSourceIP: n.OutboundSourceIP, OutboundInterface: n.OutboundInterface, HostSourceIPv4: n.HostSourceIPv4, HostSourceIPv6: n.HostSourceIPv6}))
	credentialSeen := map[string]bool{}
	add := func(credential desiredstate.Credential) {
		if !credentialSeen[credential.ID] {
			state.Credentials = append(state.Credentials, credential)
			credentialSeen[credential.ID] = true
		}
	}
	for _, entry := range access {
		state.Users = append(state.Users, desiredstate.User{ID: entry.User.ID, Enabled: true, ExpiresAt: entry.User.ExpiresAt})
	}
	configuredGroups, err := snapshotList(func(page, size int) ([]Group, int, error) {
		return s.Repository.Groups(ctx, nodeID, page, size)
	})
	if err != nil {
		return state, enabled, err
	}
	if node.CoreOptional(n.Capabilities) && (len(configuredGroups) > 0 || len(outbounds) > 0) {
		return state, enabled, node.ErrNoUserCore
	}
	for _, group := range configuredGroups {
		if group.Enabled {
			if err := s.validateSavedGroup(ctx, group); err != nil {
				return state, enabled, err
			}
			state.OutboundGroups = append(state.OutboundGroups, group.Desired())
		}
	}
	for _, record := range outbounds {
		if !record.Enabled {
			continue
		}
		outbound := desiredstate.Outbound{SourceIP: record.SourceIP, SourceInterface: record.SourceInterface, ID: record.ID, Protocol: record.Protocol, Address: record.Address, Port: record.Port, Enabled: true, CredentialID: record.CredentialID, TargetNodeID: record.TargetNodeID, Settings: record.Settings, FailurePolicy: record.FailurePolicy, BackupTargetID: record.BackupOutboundID, SupportTCP: record.SupportTCP, SupportUDP: record.SupportUDP, ProbeURL: record.ProbeURL, ProbeInterval: record.ProbeInterval}
		if record.CredentialID != "" {
			credential, err := s.Repository.Credential(ctx, record.CredentialID)
			if err != nil {
				return state, enabled, err
			}
			add(credential)
		}
		state.Outbounds = append(state.Outbounds, outbound)
	}
	for _, record := range inbounds {
		inbound, err := renderInboundBase(n, record)
		if err != nil {
			return state, enabled, err
		}
		// The intent is taken before the auto-disable below: an inbound the
		// Owner enabled stays in it even while it has no users.
		if record.Enabled {
			enabled = append(enabled, record.ID)
		}
		if record.InternalRelay {
			if record.RelayCredentialID != "" {
				credential, err := s.Repository.Credential(ctx, record.RelayCredentialID)
				if err != nil {
					return state, enabled, err
				}
				add(credential)
				inbound.CredentialIDs = append(inbound.CredentialIDs, credential.ID)
			}
			bindings, err := s.Repository.Bindings(ctx, record.ID)
			if err != nil {
				return state, enabled, err
			}
			if inbound.Protocol == "wireguard" {
				copy := *inbound.Settings.WireGuard
				copy.Peers = append([]desiredstate.WireGuardPeer(nil), copy.Peers...)
				inbound.Settings.WireGuard = &copy
			}
			for _, binding := range bindings {
				credential, err := s.Repository.Credential(ctx, binding.CredentialID)
				if err != nil {
					return state, enabled, err
				}
				add(credential)
				inbound.CredentialIDs = append(inbound.CredentialIDs, credential.ID)
				if inbound.Protocol == "wireguard" {
					public, err := publicKey(credential.Secret)
					if err != nil {
						return state, enabled, err
					}
					inbound.Settings.WireGuard.Peers = append(inbound.Settings.WireGuard.Peers, desiredstate.WireGuardPeer{PublicKey: public, AllowedIPs: binding.TunnelAddresses, CredentialID: credential.ID})
				}
			}
		} else {
			if inbound.Protocol == "wireguard" {
				copy := *inbound.Settings.WireGuard
				copy.Peers = append([]desiredstate.WireGuardPeer(nil), copy.Peers...)
				inbound.Settings.WireGuard = &copy
			}
			allowed := map[string]bool{}
			for _, id := range record.AllowedUserIDs {
				allowed[id] = true
			}
			for _, entry := range access {
				member := false
				for _, id := range entry.InboundIDs {
					if id == record.ID {
						member = true
						break
					}
				}
				if !member {
					continue
				}
				if len(allowed) > 0 && !allowed[entry.User.ID] {
					continue
				}
				for _, credential := range entry.Credentials {
					if credential.Protocol != inbound.Protocol {
						continue
					}
					desired := desiredstate.Credential{ID: credential.ID, Protocol: credential.Protocol, UserID: credential.UserID, DeviceID: credential.DeviceID, Username: credential.Username, Secret: credential.Secret}
					if credential.Protocol == "wireguard" {
						desired.Secret = ""
						desired.PublicKey = credential.PublicKey
						addresses, err := s.Repository.deviceAddresses(ctx, record.ID, credential.DeviceID, record.Settings, preview)
						if err != nil {
							return state, enabled, err
						}
						inbound.Settings.WireGuard.Peers = append(inbound.Settings.WireGuard.Peers, desiredstate.WireGuardPeer{PublicKey: credential.PublicKey, AllowedIPs: addresses, CredentialID: credential.ID})
					}
					add(desired)
					inbound.CredentialIDs = append(inbound.CredentialIDs, credential.ID)
				}
			}
		}
		if len(inbound.CredentialIDs) == 0 && inbound.Protocol != "forward" {
			inbound.Enabled = false
		}
		state.Inbounds = append(state.Inbounds, inbound)
	}
	if s.Policies != nil {
		rules, err := s.Policies.ForNode(ctx, nodeID)
		if err != nil {
			return state, enabled, err
		}
		state.Policies = rules
	}
	if err := s.expandServerEgress(ctx, n, &state); err != nil {
		return state, enabled, err
	}
	cores := node.EnabledCores(n.Capabilities)
	if err := node.RequireOutboundSourceSupport(state, n.Capabilities, n.Name); err != nil {
		return state, enabled, err
	}
	if err := node.RequireOutboundClientSupport(state, n.Capabilities, n.Name); err != nil {
		return state, enabled, err
	}
	if err := desiredstate.RequireKeywordSupport(state, node.KeywordCapabilities(cores)); err != nil {
		return state, enabled, fmt.Errorf("%w: 该服务器的 Agent 不支持关键字规则，请先升级 Agent", desiredstate.ErrKeywordUnsupported)
	}
	if err := desiredstate.RequireExpandedPolicySupport(state, node.KeywordCapabilities(cores)); err != nil {
		return state, enabled, err
	}
	if err := desiredstate.RequireNativeRuleSetSupport(state, node.KeywordCapabilities(cores)); err != nil {
		return state, enabled, fmt.Errorf("%w: 该服务器的 Agent 不支持原生规则集，请先升级 Agent", err)
	}
	if err := desiredstate.RequirePortHopSupport(state, n.Capabilities.GetPortHopSupported()); err != nil {
		return state, enabled, fmt.Errorf("%w: 该服务器的 Agent 不支持端口跳跃，请先升级 Agent", desiredstate.ErrPortHopUnsupported)
	}
	chains, err := snapshotList(func(page, size int) ([]Chain, int, error) {
		return s.Repository.Chains(ctx, nodeID, page, size)
	})
	if err != nil {
		return state, enabled, err
	}
	for _, chain := range chains {
		if !chain.Enabled {
			continue
		}
		if _, err := s.validateChain(ctx, chain.ID, chainInput(chain)); err != nil {
			return state, enabled, err
		}
		state.ProxyChains = append(state.ProxyChains, chain.Desired())
		applyChainContinuation(&state, nodeID, chain)
	}
	return state, enabled, state.Validate()
}

// Publication and the status projection share the access-independent listener fields.
func renderInboundBase(n node.Node, record Inbound) (desiredstate.Inbound, error) {
	// A component being added or removed is not selectable yet: its capability
	// report is stale in both directions.
	if node.CoreSelectionIsBlocked(n, record.Core) {
		return desiredstate.Inbound{}, fmt.Errorf("inbound %s: %w", record.ID, ErrCoreSelectionPending)
	}
	if err := ValidateInboundCore(n.Capabilities, record.Core, record.Protocol); err != nil {
		return desiredstate.Inbound{}, err
	}
	// A stored inbound is published only to a core that has declared the
	// xhttp/Reality settings contract: a revision restored from a backup, or
	// one older than the capability report, must not reach an Agent that would
	// silently ignore the settings.
	if err := ValidateInboundServerSettings(n.Capabilities, record.Core, record.Protocol, record.Settings); err != nil {
		return desiredstate.Inbound{}, fmt.Errorf("入站「%s」（%s）：%w", record.Name, record.ID, err)
	}
	if err := ValidateInboundSNIGuard(n.Capabilities, n.NginxCoreSupported, record.Settings, true); err != nil {
		return desiredstate.Inbound{}, fmt.Errorf("入站「%s」（%s）：%w", record.Name, record.ID, err)
	}
	// An acme inbound is published with the pair read from the certificate
	// library; one without a pair must fail the publication instead of reaching
	// a node without its certificate.
	if record.TLSSource == TLSSourceACME && record.Settings.PrivateKeyPEM == "" {
		return desiredstate.Inbound{}, fmt.Errorf("inbound %s: 所选证书尚未签发成功，无法发布", record.ID)
	}
	inbound := desiredstate.Inbound{EgressSourceIP: record.EgressSourceIP, Core: record.Core, ID: record.ID, Protocol: record.Protocol, Listen: record.Listen, Port: record.Port, Enabled: record.Enabled, DefaultOutbound: record.DefaultOutbound, SubscriptionVisible: record.SubscriptionVisible && !record.InternalRelay, Settings: record.Settings, CredentialIDs: []string{}}
	return inbound, nil
}

// A receiving chain hop overrides the listener's default outbound.
func applyChainContinuation(state *desiredstate.State, nodeID string, chain Chain) {
	for index, hop := range chain.Hops {
		if hop.TargetNodeID != nodeID {
			continue
		}
		next := chain.FinalOutboundID
		if index+1 < len(chain.Hops) {
			next = chain.Hops[index+1].OutboundID
		}
		for position := range state.Inbounds {
			if state.Inbounds[position].ID == hop.TargetInboundID {
				// Keep the chain's data and end-to-end health probe on the
				// declared path. A standalone hop's Direct fallback must not
				// silently turn this chain into a different exit.
				continuation := next
				for _, outbound := range state.Outbounds {
					if outbound.ID == next && outbound.Protocol != "direct" && outbound.Protocol != "block" {
						copy := outbound
						copy.ID = "_chain_continue_" + chain.ID
						copy.FailurePolicy = "Block"
						copy.BackupTargetID = ""
						state.Outbounds = append(state.Outbounds, copy)
						continuation = copy.ID
						break
					}
				}
				state.Inbounds[position].DefaultOutbound = continuation
			}
		}
	}
}
