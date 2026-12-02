package desiredstate

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Egress source selection modes carried in Network and Inbound. Empty means
// every connection uses the configured source address (the v1.7.5 behavior).
const (
	EgressModeAll          = ""
	EgressModeOnlyListed   = "only_listed"
	EgressModeExceptListed = "except_listed"

	MaxHostListEntries = 1000
	MaxHostListDomains = 256
)

// Condition classes Xray single-rule splicing cannot combine twice.
const (
	EgressConflictDomain = "domain"
	EgressConflictIP     = "ip"
)

// ErrEgressListXrayConflict reports that an egress list (the node's core
// outbound list or an inbound's list) shares a condition class (domain or IP)
// with a policy reaching the direct outbounds it rebinds, or that an
// except-listed inbound list shares a class with the core outbound list. Xray
// single-rule splicing cannot express either.
var ErrEgressListXrayConflict = errors.New("egress_list_xray_conflict")

// EgressListConflict is one conflicting pair. InboundID is empty for the
// node's core outbound list; PolicyID is empty when the other side is the core
// outbound list.
type EgressListConflict struct {
	InboundID string
	PolicyID  string
	Class     string
}

// EgressListXrayConflictError carries every conflict found while unwrapping to
// ErrEgressListXrayConflict.
type EgressListXrayConflictError struct {
	Conflicts []EgressListConflict
}

func (e *EgressListXrayConflictError) Error() string {
	parts := make([]string, 0, len(e.Conflicts))
	for _, c := range e.Conflicts {
		list := "outbound list"
		if c.InboundID != "" {
			list = "inbound " + c.InboundID + " list"
		}
		other := "outbound list"
		if c.PolicyID != "" {
			other = "policy " + c.PolicyID
		}
		parts = append(parts, fmt.Sprintf("%s vs %s (%s)", list, other, c.Class))
	}
	return "egress_list_xray_conflict: " + strings.Join(parts, "; ")
}

func (e *EgressListXrayConflictError) Unwrap() error {
	return ErrEgressListXrayConflict
}

// EgressList is the set of destinations a node, inbound or host egress source
// mode matches against. Host lists use only Domains and CIDRs; node and inbound
// lists may also carry Suffixes, Keywords and expanded native RuleSets.
type EgressList struct {
	Domains  []string  `json:"domains,omitempty"`
	Suffixes []string  `json:"suffixes,omitempty"`
	Keywords []string  `json:"keywords,omitempty"`
	CIDRs    []string  `json:"cidrs,omitempty"`
	RuleSets []RuleSet `json:"rule_sets,omitempty"`
}

// Count returns the number of inline match entries, excluding native rule sets.
func (l EgressList) Count() int {
	return len(l.Domains) + len(l.Suffixes) + len(l.Keywords) + len(l.CIDRs)
}

// Empty reports whether the list carries neither inline entries nor rule sets.
func (l EgressList) Empty() bool {
	return l.Count() == 0 && len(l.RuleSets) == 0
}

func validEgressMode(mode string) bool {
	return mode == EgressModeAll || mode == EgressModeOnlyListed || mode == EgressModeExceptListed
}

// EgressListXrayConflicts returns every combination Xray rule splicing cannot
// render, or nil. nodeList says whether the node's core outbound list is
// rendered by Xray (the node has an enabled Xray core); xrayInbounds names the
// listed inbounds rendered by Xray. Three kinds are checked:
//
//  1. the core outbound list against enabled policies reaching
//     ListedDirectOutbounds;
//  2. each listed inbound's list against enabled policies reaching
//     InboundListedDirectOutbounds;
//  3. an except-listed inbound's list against the core outbound list, because
//     its listed connections return to the original target and are then
//     spliced again with the core outbound list.
func EgressListXrayConflicts(state State, nodeList bool, xrayInbounds map[string]bool) error {
	reach := newEgressReach(state)
	var conflicts []EgressListConflict
	add := func(inboundID, policyID string, aDomain, aIP, bDomain, bIP bool) {
		if aDomain && bDomain {
			conflicts = append(conflicts, EgressListConflict{InboundID: inboundID, PolicyID: policyID, Class: EgressConflictDomain})
		}
		if aIP && bIP {
			conflicts = append(conflicts, EgressListConflict{InboundID: inboundID, PolicyID: policyID, Class: EgressConflictIP})
		}
	}
	policies := make([]Policy, 0, len(state.Policies))
	for _, p := range state.Policies {
		if p.Enabled && (len(p.Scope.NodeIDs) == 0 || slices.Contains(p.Scope.NodeIDs, state.NodeID)) {
			policies = append(policies, p)
		}
	}

	nodeListed := nodeList && state.Network != nil && state.Network.OutboundListed() && state.Network.OutboundSourceList != nil
	var nodeDomain, nodeIP bool
	nodeTargets := setOf(state.ListedDirectOutbounds())
	if nodeListed {
		nodeDomain, nodeIP = state.Network.OutboundSourceList.ConditionClasses()
		if len(nodeTargets) > 0 {
			for _, p := range policies {
				policyDomain, policyIP := matchConditionClasses(p.Match)
				if (nodeDomain && policyDomain || nodeIP && policyIP) && reach.policyReaches(p, nodeTargets) {
					add("", p.ID, nodeDomain, nodeIP, policyDomain, policyIP)
				}
			}
		}
	}

	inboundTargets := setOf(state.InboundListedDirectOutbounds())
	credentials := make(map[string]Credential, len(state.Credentials))
	for _, credential := range state.Credentials {
		credentials[credential.ID] = credential
	}
	for _, in := range state.Inbounds {
		if !in.Enabled || !in.EgressListed() || !xrayInbounds[in.ID] || in.EgressSourceList == nil {
			continue
		}
		listDomain, listIP := in.EgressSourceList.ConditionClasses()
		if len(inboundTargets) > 0 {
			for _, p := range policies {
				policyDomain, policyIP := matchConditionClasses(p.Match)
				if (listDomain && policyDomain || listIP && policyIP) &&
					policyMatchesInbound(p.Scope, in, credentials) && reach.policyReaches(p, inboundTargets) {
					add(in.ID, p.ID, listDomain, listIP, policyDomain, policyIP)
				}
			}
		}
		if in.EgressSourceMode == EgressModeExceptListed && nodeListed && len(nodeTargets) > 0 {
			add(in.ID, "", listDomain, listIP, nodeDomain, nodeIP)
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	slices.SortFunc(conflicts, func(a, b EgressListConflict) int {
		if c := strings.Compare(a.InboundID, b.InboundID); c != 0 {
			return c
		}
		if c := strings.Compare(a.PolicyID, b.PolicyID); c != 0 {
			return c
		}
		return strings.Compare(a.Class, b.Class)
	})
	return &EgressListXrayConflictError{Conflicts: conflicts}
}

func policyMatchesInbound(scope Scope, in Inbound, credentials map[string]Credential) bool {
	if len(scope.UserIDs) == 0 && len(scope.DeviceIDs) == 0 {
		return true
	}
	for _, id := range in.CredentialIDs {
		if credential, ok := credentials[id]; ok && scope.MatchesCredential(credential) {
			return true
		}
	}
	return false
}

func setOf(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// egressReach answers whether a policy's action can land on a set of direct
// outbounds, directly, through an OutboundGroup member, a proxy chain's first
// hop, or a failure policy and backup target.
type egressReach struct {
	firstDirect string
	outbounds   map[string]Outbound
	groups      map[string]OutboundGroup
	chains      map[string]ProxyChain
}

func newEgressReach(state State) egressReach {
	r := egressReach{
		outbounds: make(map[string]Outbound, len(state.Outbounds)),
		groups:    make(map[string]OutboundGroup, len(state.OutboundGroups)),
		chains:    make(map[string]ProxyChain, len(state.ProxyChains)),
	}
	for _, out := range state.Outbounds {
		if !out.Enabled {
			continue
		}
		r.outbounds[out.ID] = out
		if r.firstDirect == "" && out.Protocol == "direct" {
			r.firstDirect = out.ID
		}
	}
	for _, group := range state.OutboundGroups {
		r.groups[group.ID] = group
	}
	for _, chain := range state.ProxyChains {
		r.chains[chain.ID] = chain
	}
	return r
}

func (r egressReach) failoverReaches(mode, backupID string, targets map[string]bool, visited map[string]bool) bool {
	if mode == "Direct" {
		return targets[r.firstDirect]
	}
	if kind := BackupKind(mode); kind != "" {
		return r.targetReaches(kind, stripTargetPrefix(backupID), targets, visited)
	}
	return false
}

func (r egressReach) targetReaches(kind, id string, targets map[string]bool, visited map[string]bool) bool {
	if id == "" {
		return false
	}
	key := kind + ":" + id
	if visited[key] {
		return false
	}
	visited[key] = true
	switch kind {
	case "Outbound":
		if targets[id] {
			return true
		}
		if out, ok := r.outbounds[id]; ok {
			return r.failoverReaches(out.FailurePolicy, out.BackupTargetID, targets, visited)
		}
	case "OutboundGroup":
		group, ok := r.groups[id]
		if !ok {
			return false
		}
		for _, member := range group.Members {
			if targets[member.OutboundID] {
				return true
			}
		}
		return r.failoverReaches(group.Failover, group.BackupTargetID, targets, visited)
	case "ProxyChain":
		chain, ok := r.chains[id]
		if !ok {
			return false
		}
		if len(chain.OutboundIDs) > 0 && targets[chain.OutboundIDs[0]] {
			return true
		}
		return r.failoverReaches(chain.Failover, chain.BackupTargetID, targets, visited)
	}
	return false
}

func (r egressReach) policyReaches(p Policy, targets map[string]bool) bool {
	visited := map[string]bool{}
	targetID := stripTargetPrefix(p.Action.TargetID)
	switch p.Action.Type {
	case "Direct":
		return targets[r.firstDirect]
	case "Outbound":
		if targets[targetID] {
			return true
		}
		return r.failoverReaches(p.Action.Failover, p.Action.BackupID, targets, visited)
	case "OutboundGroup":
		if group, ok := r.groups[targetID]; ok {
			for _, member := range group.Members {
				if targets[member.OutboundID] {
					return true
				}
			}
		}
		return r.failoverReaches(p.Action.Failover, p.Action.BackupID, targets, visited)
	case "ProxyChain":
		if chain, ok := r.chains[targetID]; ok && len(chain.OutboundIDs) > 0 && targets[chain.OutboundIDs[0]] {
			return true
		}
		return r.failoverReaches(p.Action.Failover, p.Action.BackupID, targets, visited)
	default:
		return false
	}
}

func stripTargetPrefix(value string) string {
	value = strings.TrimPrefix(value, "group:")
	return strings.TrimPrefix(value, "chain:")
}

// ConditionClasses reports the address classes an expanded list matches.
func (list EgressList) ConditionClasses() (hasDomain, hasIP bool) {
	hasDomain = len(list.Domains) > 0 || len(list.Suffixes) > 0 || len(list.Keywords) > 0
	hasIP = len(list.CIDRs) > 0
	for _, set := range list.RuleSets {
		switch set.Behavior {
		case "domain":
			hasDomain = true
		case "ipcidr":
			hasIP = true
		}
	}
	return hasDomain, hasIP
}

func matchConditionClasses(match Match) (hasDomain, hasIP bool) {
	hasDomain = len(match.Domains) > 0 || len(match.Suffixes) > 0 || len(match.Keywords) > 0
	hasIP = len(match.CIDRs) > 0
	for _, set := range match.RuleSets {
		switch set.Behavior {
		case "domain":
			hasDomain = true
		case "ipcidr":
			hasIP = true
		}
	}
	return hasDomain, hasIP
}
