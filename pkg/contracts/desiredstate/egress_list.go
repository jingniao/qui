package desiredstate

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Egress source selection modes carried in Network. Empty means every
// connection uses the configured source address (the v1.7.5 behavior).
const (
	EgressModeAll          = ""
	EgressModeOnlyListed   = "only_listed"
	EgressModeExceptListed = "except_listed"

	MaxHostListEntries = 1000
	MaxHostListDomains = 256
)

// ErrEgressListXrayConflict reports that an enabled policy targeting a listed
// direct outbound (or a group/failover reaching one) shares a condition class
// (domain or IP) with the node's outbound egress list, which Xray single-rule
// splicing cannot express.
var ErrEgressListXrayConflict = errors.New("egress_list_xray_conflict")

// EgressListXrayConflictError identifies the conflicting policy while unwrapping
// to ErrEgressListXrayConflict.
type EgressListXrayConflictError struct {
	PolicyID   string
	PolicyName string
}

func (e *EgressListXrayConflictError) Error() string {
	if e.PolicyName != "" {
		return fmt.Sprintf("egress_list_xray_conflict: policy %s (%s)", e.PolicyID, e.PolicyName)
	}
	return fmt.Sprintf("egress_list_xray_conflict: policy %s", e.PolicyID)
}

func (e *EgressListXrayConflictError) Unwrap() error {
	return ErrEgressListXrayConflict
}

// EgressList is the set of destinations a node or host egress source mode
// matches against. Host lists use only Domains and CIDRs; node lists may also
// carry Suffixes, Keywords and expanded native RuleSets.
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

// EgressListXrayConflict reports whether any enabled policy on state targets a
// ListedDirectOutbounds entry (directly, through an OutboundGroup member, or
// through failover) while matching the same address class (domain or IP) as
// state.Network.OutboundSourceList.
func EgressListXrayConflict(state State) error {
	if state.Network == nil || !state.Network.OutboundListed() || state.Network.OutboundSourceList == nil {
		return nil
	}
	listHasDomain, listHasIP := egressListConditionClasses(*state.Network.OutboundSourceList)
	if !listHasDomain && !listHasIP {
		return nil
	}
	listed := make(map[string]bool)
	for _, id := range state.ListedDirectOutbounds() {
		listed[id] = true
	}
	if len(listed) == 0 {
		return nil
	}
	firstDirect := ""
	outbounds := make(map[string]Outbound, len(state.Outbounds))
	for _, out := range state.Outbounds {
		if !out.Enabled {
			continue
		}
		outbounds[out.ID] = out
		if firstDirect == "" && out.Protocol == "direct" {
			firstDirect = out.ID
		}
	}
	groups := make(map[string]OutboundGroup, len(state.OutboundGroups))
	for _, group := range state.OutboundGroups {
		groups[group.ID] = group
	}
	chains := make(map[string]ProxyChain, len(state.ProxyChains))
	for _, chain := range state.ProxyChains {
		chains[chain.ID] = chain
	}

	var targetReachesListed func(kind, id string, visited map[string]bool) bool
	failoverReachesListed := func(mode, backupID string, visited map[string]bool) bool {
		if mode == "Direct" {
			return listed[firstDirect]
		}
		if kind := BackupKind(mode); kind != "" {
			return targetReachesListed(kind, stripTargetPrefix(backupID), visited)
		}
		return false
	}
	targetReachesListed = func(kind, id string, visited map[string]bool) bool {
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
			if listed[id] {
				return true
			}
			if out, ok := outbounds[id]; ok {
				return failoverReachesListed(out.FailurePolicy, out.BackupTargetID, visited)
			}
		case "OutboundGroup":
			group, ok := groups[id]
			if !ok {
				return false
			}
			for _, member := range group.Members {
				if listed[member.OutboundID] {
					return true
				}
			}
			return failoverReachesListed(group.Failover, group.BackupTargetID, visited)
		case "ProxyChain":
			chain, ok := chains[id]
			if !ok {
				return false
			}
			if len(chain.OutboundIDs) > 0 && listed[chain.OutboundIDs[0]] {
				return true
			}
			return failoverReachesListed(chain.Failover, chain.BackupTargetID, visited)
		}
		return false
	}

	policyReachesListed := func(p Policy) bool {
		visited := map[string]bool{}
		targetID := stripTargetPrefix(p.Action.TargetID)
		switch p.Action.Type {
		case "Direct":
			return listed[firstDirect]
		case "Outbound":
			if listed[targetID] {
				return true
			}
			return failoverReachesListed(p.Action.Failover, p.Action.BackupID, visited)
		case "OutboundGroup":
			if group, ok := groups[targetID]; ok {
				for _, member := range group.Members {
					if listed[member.OutboundID] {
						return true
					}
				}
			}
			return failoverReachesListed(p.Action.Failover, p.Action.BackupID, visited)
		case "ProxyChain":
			if chain, ok := chains[targetID]; ok && len(chain.OutboundIDs) > 0 && listed[chain.OutboundIDs[0]] {
				return true
			}
			return failoverReachesListed(p.Action.Failover, p.Action.BackupID, visited)
		default:
			return false
		}
	}

	for _, p := range state.Policies {
		if !p.Enabled {
			continue
		}
		if len(p.Scope.NodeIDs) > 0 && !slices.Contains(p.Scope.NodeIDs, state.NodeID) {
			continue
		}
		policyHasDomain, policyHasIP := matchConditionClasses(p.Match)
		if !(listHasDomain && policyHasDomain || listHasIP && policyHasIP) {
			continue
		}
		if policyReachesListed(p) {
			return &EgressListXrayConflictError{
				PolicyID:   p.ID,
				PolicyName: p.Name,
			}
		}
	}
	return nil
}

func stripTargetPrefix(value string) string {
	value = strings.TrimPrefix(value, "group:")
	return strings.TrimPrefix(value, "chain:")
}

func egressListConditionClasses(list EgressList) (hasDomain, hasIP bool) {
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
