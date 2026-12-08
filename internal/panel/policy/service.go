package policy

import (
	"context"
	"errors"
	"fmt"
	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/panel/user"
	"proxycontrol/pkg/contracts/desiredstate"
	shared "proxycontrol/pkg/contracts/policy"
	"strings"
)

// ErrEgressListEmpty is returned when a node's outbound destination list expands
// to no inline matchers and no native rule sets.
var ErrEgressListEmpty = errors.New("名单引用的规则集都已停用或为空")

var _ proxy.NetworkResolver = (*Service)(nil)

type Nodes interface {
	Get(context.Context, string) (node.Node, error)
	Group(context.Context, string) (node.Group, error)
	GroupIDsForNode(context.Context, string) ([]string, error)
	LiveIDs(context.Context) ([]string, error)
}
type Users interface {
	Get(context.Context, string) (user.User, error)
	Device(context.Context, string) (user.Device, error)
}
type Proxies interface {
	Outbound(context.Context, string, bool) (proxy.Outbound, error)
	Inbound(context.Context, string, bool) (proxy.Inbound, error)
	Inbounds(context.Context, string, int, int, bool) ([]proxy.Inbound, int, error)
	Group(context.Context, string) (proxy.Group, error)
	Chain(context.Context, string) (proxy.Chain, error)
}
type Settings interface {
	ReadSetup(context.Context) (string, string, error)
}
type Service struct {
	Repository       *Repository
	Nodes            Nodes
	Users            Users
	Proxies          Proxies
	Settings         Settings
	NodeCapabilities func(context.Context, string) ([]desiredstate.CoreKeywordCapability, error)
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
func (s *Service) Save(ctx context.Context, ruleID string, input Input) (Record, error) {
	for _, id := range input.Scope.UserIDs {
		if _, err := s.Users.Get(ctx, id); err != nil {
			return Record{}, errors.New("policy user not found")
		}
	}
	// v1.1 scopes policies per user: a user has one hidden access identity,
	// so a user scope is exactly what a device scope was (migration 0113
	// rewrote the stored ones).
	if len(input.Scope.DeviceIDs) > 0 {
		return Record{}, errors.New("policy device scope was removed in v1.1; scope the policy to users")
	}
	for _, id := range input.Scope.NodeIDs {
		if n, err := s.Nodes.Get(ctx, id); err != nil || n.DeletedAt != "" {
			return Record{}, errors.New("policy node not found")
		} else if node.CoreOptional(n.Capabilities) {
			return Record{}, node.ErrNoUserCore
		}
	}
	for _, id := range input.Scope.GroupIDs {
		if _, err := s.Nodes.Group(ctx, id); err != nil {
			return Record{}, errors.New("policy node group not found")
		}
	}
	for _, id := range input.Match.ServiceIDs {
		set, err := s.Repository.Service(ctx, id)
		if err != nil {
			return Record{}, errors.New("service rule not found")
		}
		if set.Purpose != node.ServicePurposeRouting {
			return Record{}, node.ServicePurposeMismatch(set.Name, set.Purpose)
		}
	}
	if input.Timezone == "" {
		_, zone, err := s.Settings.ReadSetup(ctx)
		if err != nil {
			return Record{}, err
		}
		input.Timezone = zone
	}
	if input.Action.Failover == "" {
		input.Action.Failover = "Block"
	}
	if isServerEgress(input.Action.Type) {
		if _, err := s.ServerEgressTargets(ctx, input.Action.Type, input.Action.TargetID); err != nil {
			return Record{}, err
		}
	}
	if input.Action.Type == "Outbound" || input.Action.Type == "OutboundGroup" || input.Action.Type == "ProxyChain" {
		owner, err := s.validateTarget(ctx, input.Action.Type, input.Action.TargetID, input.Match.Network)
		if err != nil {
			return Record{}, err
		}
		if len(input.Scope.NodeIDs) == 0 {
			n, err := s.Nodes.Get(ctx, owner)
			if err != nil {
				return Record{}, err
			}
			if node.CoreOptional(n.Capabilities) {
				return Record{}, node.ErrNoUserCore
			}
			input.Scope.NodeIDs = []string{owner}
		} else if len(input.Scope.NodeIDs) != 1 || input.Scope.NodeIDs[0] != owner {
			return Record{}, errors.New("proxy target policy must apply to its owning entry node")
		}
		if err := s.validateActionBackup(ctx, owner, input.Action.Failover, input.Action.BackupID, input.Match.Network); err != nil {
			return Record{}, err
		}
	}
	if s.NodeCapabilities != nil {
		hasKeywords := len(input.Match.Keywords) > 0
		if !hasKeywords {
			for _, sID := range input.Match.ServiceIDs {
				if svc, err := s.Repository.Service(ctx, sID); err == nil && svc.Enabled {
					if len(svc.Keywords) > 0 || len(svc.Sources) > 0 {
						hasKeywords = true
						break
					}
				}
			}
		}
		if hasKeywords {
			targetNodes := append([]string(nil), input.Scope.NodeIDs...)
			for _, gID := range input.Scope.GroupIDs {
				if g, err := s.Nodes.Group(ctx, gID); err == nil {
					targetNodes = append(targetNodes, g.ServerIDs...)
				}
			}
			if len(targetNodes) == 0 {
				targetNodes = []string{""}
			}
			for _, nID := range targetNodes {
				caps, err := s.NodeCapabilities(ctx, nID)
				if err == nil {
					dummyState := desiredstate.State{Policies: []desiredstate.Policy{{Enabled: true, Match: desiredstate.Match{Keywords: []string{"check"}}}}}
					if err := desiredstate.RequireKeywordSupport(dummyState, caps); err != nil {
						return Record{}, fmt.Errorf("%w: 该服务器的 Agent 不支持关键字规则，请先升级 Agent", desiredstate.ErrKeywordUnsupported)
					}
				}
			}
		}
		if err := s.requireExpandedSupport(ctx, input); err != nil {
			return Record{}, err
		}
	}
	return s.Repository.Save(ctx, ruleID, input)
}

// requireExpandedSupport rejects saving an enabled policy that expands to more
// than MaxMatchers entries when a node it names explicitly (directly or through
// a node group) runs an Agent without ExpandedPolicySupported, and names those
// nodes. A policy for every node checks every non-deleted node the same way;
// it is still checked again when the state is built, because the service sets'
// sources may not be fetched yet at save time.
func (s *Service) requireExpandedSupport(ctx context.Context, input Input) error {
	if !input.Enabled || len(input.Match.ServiceIDs) == 0 {
		return nil
	}
	allNodes := len(input.Scope.NodeIDs)+len(input.Scope.GroupIDs) == 0
	rule := input.Rule("check")
	rule.Enabled = true
	resolved, err := s.resolve(ctx, rule, false)
	if err != nil {
		return err
	}
	count := shared.MatcherCount(resolved)
	if count <= shared.MaxMatchers {
		return nil
	}
	targets := append([]string(nil), input.Scope.NodeIDs...)
	for _, groupID := range input.Scope.GroupIDs {
		if group, err := s.Nodes.Group(ctx, groupID); err == nil {
			targets = append(targets, group.ServerIDs...)
		}
	}
	if allNodes {
		ids, err := s.Nodes.LiveIDs(ctx)
		if err != nil {
			return err
		}
		targets = ids
	}
	state := desiredstate.State{Policies: []desiredstate.Policy{resolved}}
	names := []string{}
	seen := map[string]bool{}
	for _, nodeID := range targets {
		if seen[nodeID] {
			continue
		}
		seen[nodeID] = true
		caps, err := s.NodeCapabilities(ctx, nodeID)
		if err != nil || desiredstate.RequireExpandedPolicySupport(state, caps) == nil {
			continue
		}
		name := nodeID
		if n, err := s.Nodes.Get(ctx, nodeID); err == nil && n.Name != "" {
			name = n.Name
		}
		names = append(names, name)
	}
	if len(names) > 0 {
		return fmt.Errorf("%w: 策略展开规则集后有 %d 条匹配，以下服务器的 Agent 只支持 %d 条，请先升级 Agent：%s", desiredstate.ErrExpandedPolicyUnsupported, count, shared.MaxMatchers, strings.Join(names, "、"))
	}
	return nil
}

// nodeNative reports whether the node's cores read native rule set files
// (v1.5.4 item 5): at least one xray/sing-box core and every one of them
// reports NativeRuleSetsSupported. GOST renders no policies and is ignored.
func (s *Service) nodeNative(ctx context.Context, nodeID string) bool {
	if s.NodeCapabilities == nil {
		return false
	}
	caps, err := s.NodeCapabilities(ctx, nodeID)
	if err != nil {
		return false
	}
	found := false
	for _, core := range caps {
		if !desiredstate.CarriesUsers(core.Name) {
			continue
		}
		if !core.NativeRuleSetsSupported {
			return false
		}
		found = true
	}
	return found
}

// expandServiceSet appends one enabled service set's hand-written entries and
// either its native rule sets (when native is true and any exist) or its parsed
// external source entries into dst. Disabled sets contribute nothing.
func (s *Service) expandServiceSet(ctx context.Context, id string, native bool, dst *desiredstate.EgressList) error {
	service, err := s.Repository.Service(ctx, id)
	if err != nil {
		return err
	}
	return s.appendServiceSet(ctx, service, native, dst)
}

func (s *Service) appendServiceSet(ctx context.Context, service ServiceSet, native bool, dst *desiredstate.EgressList) error {
	if !service.Enabled {
		return nil
	}
	dst.Domains = append(dst.Domains, service.Domains...)
	dst.Suffixes = append(dst.Suffixes, service.Suffixes...)
	dst.Keywords = append(dst.Keywords, service.Keywords...)
	dst.CIDRs = append(dst.CIDRs, service.CIDRs...)

	if native {
		hasNative := false
		for _, src := range service.Sources {
			if src.Format != "native" {
				continue
			}
			hasNative = true
			dst.RuleSets = append(dst.RuleSets, desiredstate.RuleSet{ID: src.ID, Behavior: src.Behavior, SingBoxURL: src.URL, XrayURL: src.XrayURL, XrayTag: src.XrayTag, RefreshSeconds: src.IntervalSeconds})
		}
		if hasNative {
			return nil
		}
	}
	srcEntries, err := s.Repository.SourceEntries(ctx, service.ID)
	if err != nil {
		return err
	}
	dst.Domains = append(dst.Domains, srcEntries.Domains...)
	dst.Suffixes = append(dst.Suffixes, srcEntries.Suffixes...)
	dst.Keywords = append(dst.Keywords, srcEntries.Keywords...)
	dst.CIDRs = append(dst.CIDRs, srcEntries.CIDRs...)
	return nil
}

// ResolveNetwork builds the node's desiredstate.Network, expanding any service
// sets referenced by its core outbound destination list using the same native
// and external source rules as policy expansion, and those referenced by its
// server host list.
func (s *Service) ResolveNetwork(ctx context.Context, n node.Node) (*desiredstate.Network, error) {
	network := n.Network()
	if network.OutboundListed() {
		list := network.OutboundSourceList
		if list == nil {
			list = &desiredstate.EgressList{}
			network.OutboundSourceList = list
		}
		if len(n.OutboundSourceList.ServiceIDs) > 0 {
			native := s.nodeNative(ctx, n.ID)
			for _, id := range n.OutboundSourceList.ServiceIDs {
				if err := s.expandServiceSet(ctx, id, native, list); err != nil {
					return nil, err
				}
			}
		}
		if list.Empty() {
			return nil, ErrEgressListEmpty
		}
		if err := shared.ValidateEgressList(list, false); err != nil {
			return nil, err
		}
	}
	if network.HostListed() && len(n.HostSourceList.ServiceIDs) > 0 {
		// nftables matches the host list by address, so only exact domains and
		// CIDRs of a rule set apply. Suffix, keyword and wildcard entries are left
		// out on purpose (Owner decision 2026-12-08) and the settings page names
		// them; an entry also written by hand counts once.
		list := network.HostSourceList
		for _, id := range n.HostSourceList.ServiceIDs {
			expanded := &desiredstate.EgressList{}
			if err := s.expandServiceSet(ctx, id, false, expanded); err != nil {
				return nil, err
			}
			for _, domain := range expanded.Domains {
				if !strings.Contains(domain, "*") {
					list.Domains = append(list.Domains, domain)
				}
			}
			list.CIDRs = append(list.CIDRs, expanded.CIDRs...)
		}
		list.Domains = uniqueStrings(list.Domains)
		list.CIDRs = uniqueStrings(list.CIDRs)
		if list.Empty() {
			return nil, ErrEgressListEmpty
		}
		if err := shared.ValidateEgressList(list, true); err != nil {
			return nil, err
		}
	}
	return desiredstate.NetworkOrNil(network), nil
}

// resolve expands the service sets a policy names. With native set (the node's
// cores read rule set files), a set that has native sources contributes one
// desiredstate.RuleSet per native source instead of its expanded yaml/text
// sources; its hand-written entries still expand. Without native the native
// sources contribute nothing.
func (s *Service) resolve(ctx context.Context, rule desiredstate.Policy, native bool) (desiredstate.Policy, error) {
	if len(rule.Match.ServiceIDs) > 0 {
		expanded := desiredstate.EgressList{
			Domains:  rule.Match.Domains,
			Suffixes: rule.Match.Suffixes,
			Keywords: rule.Match.Keywords,
			CIDRs:    rule.Match.CIDRs,
			RuleSets: rule.Match.RuleSets,
		}
		for _, id := range rule.Match.ServiceIDs {
			if err := s.expandServiceSet(ctx, id, native, &expanded); err != nil {
				return rule, err
			}
		}
		rule.Match.Domains = expanded.Domains
		rule.Match.Suffixes = expanded.Suffixes
		rule.Match.Keywords = expanded.Keywords
		rule.Match.CIDRs = expanded.CIDRs
		rule.Match.RuleSets = expanded.RuleSets
	}
	if len(rule.Match.ServiceIDs) > 0 && shared.MatcherCount(rule) == 0 && len(rule.Match.RuleSets) == 0 {
		rule.Enabled = false
	}
	rule.Match.ServiceIDs = nil
	// The expanded policy may exceed the 2000 entries an Owner can write into
	// one policy; whether the node's Agent accepts that is checked against its
	// capabilities when the state is built (RequireExpandedPolicySupport).
	if count := shared.MatcherCount(rule); count > shared.MaxExpandedMatchers {
		return rule, fmt.Errorf("%w: 策略「%s」展开规则集后有 %d 条匹配，超过上限 %d 条，请减少引用的规则集", shared.ErrMatcherLimit, rule.Name, count, shared.MaxExpandedMatchers)
	}
	err := validateNodePolicy(&rule, shared.ValidateExpanded)
	return rule, err
}
func (s *Service) ForNode(ctx context.Context, nodeID string) ([]desiredstate.Policy, error) {
	return s.forNode(ctx, nodeID, nil)
}

// ForNodePublication includes disabled drafts in the requested scope so the
// status can count acknowledgements while a policy is being removed.
func (s *Service) ForNodePublication(ctx context.Context, nodeID string, ids map[string]bool) ([]desiredstate.Policy, error) {
	return s.forNode(ctx, nodeID, ids)
}

func (s *Service) forNode(ctx context.Context, nodeID string, publicationIDs map[string]bool) ([]desiredstate.Policy, error) {
	if n, err := s.Nodes.Get(ctx, nodeID); err != nil {
		return nil, err
	} else if node.CoreOptional(n.Capabilities) {
		// Global and group policies have no user runtime on this node.
		return []desiredstate.Policy{}, nil
	}
	groups, err := s.Nodes.GroupIDsForNode(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	rules, err := s.Repository.Rules(ctx, publicationIDs)
	if err != nil {
		return nil, err
	}
	native := s.nodeNative(ctx, nodeID)
	filtered := []desiredstate.Policy{}
	for _, rule := range rules {
		if len(rule.Scope.NodeIDs) > 0 && !contains(rule.Scope.NodeIDs, nodeID) {
			continue
		}
		if len(rule.Scope.GroupIDs) > 0 {
			found := false
			for _, group := range groups {
				if contains(rule.Scope.GroupIDs, group) {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		rule.Scope.NodeIDs = []string{nodeID}
		rule.Scope.GroupIDs = nil
		if !rule.Enabled {
			filtered = append(filtered, rule)
			continue
		}
		if rule.Action.Type != "Direct" && rule.Action.Type != "Block" && !isServerEgress(rule.Action.Type) {
			owner, err := s.validateTarget(ctx, rule.Action.Type, rule.Action.TargetID, rule.Match.Network)
			if err != nil || owner != nodeID {
				return nil, errors.New("policy target unavailable or transport capability changed; update the policy before publication")
			}
			if err := s.validateActionBackup(ctx, owner, rule.Action.Failover, rule.Action.BackupID, rule.Match.Network); err != nil {
				return nil, err
			}
		}
		rule, err = s.resolve(ctx, rule, native)
		if err != nil {
			return nil, err
		}
		filtered = append(filtered, rule)
	}
	return shared.Sort(filtered), nil
}
