package xray

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"proxycontrol/internal/agent/hostnet"
	"proxycontrol/pkg/contracts/desiredstate"
	shared "proxycontrol/pkg/contracts/policy"
)

const (
	egressListBoundSuffix    = "_list_bound"
	egressListSelectorPrefix = "_access_list_selector_"
)

// applyEgressList clones listed direct freedom outbounds with the node's core
// source binding (and ListEgressMark when a server-wide enforced source is set)
// and splices the node egress list conditions into every non-probe routing rule
// targeting those outbounds or a balancer referencing them. Inbound egress
// clones (~egress~) are left untouched because inbound egress IP takes priority.
func applyEgressList(doc *configDocument, state desiredstate.State, options RenderOptions) error {
	if state.Network == nil || !state.Network.OutboundListed() {
		return nil
	}
	list := cloneEgressList(state.Network.OutboundSourceList)
	if err := shared.ValidateEgressList(list, false); err != nil {
		return err
	}
	if list.Empty() {
		return errors.New("outbound source list mode requires a non-empty list")
	}
	listDomains, listIPs := compileAddressMatchers(list.Domains, list.Suffixes, list.Keywords, list.CIDRs, list.RuleSets)

	listed := make(map[string]bool)
	for _, id := range state.ListedDirectOutbounds() {
		listed[id] = true
	}
	if len(listed) == 0 {
		return nil
	}

	existingOutTags := make(map[string]bool, len(doc.Outbounds))
	for _, out := range doc.Outbounds {
		existingOutTags[out.Tag] = true
	}
	selectorTags := make(map[string]bool)
	for _, bal := range doc.Routing.Balancers {
		for _, sel := range bal.Selector {
			selectorTags[sel] = true
		}
	}

	bindNetwork := desiredstate.Network{
		OutboundSourceIP:  state.Network.OutboundSourceIP,
		OutboundInterface: state.Network.OutboundInterface,
	}
	markBound := state.Network.HostSourceIPv4 != "" || state.Network.HostSourceIPv6 != ""

	boundOutbounds := make(map[string]string)
	var addedOutbounds []outboundConfig
	for _, out := range doc.Outbounds {
		if out.egressSourceIP != "" || out.Protocol != "freedom" || !listed[out.sourceID] {
			continue
		}
		cloneTag := egressListBoundTag(out.Tag, selectorTags[out.Tag])
		if existingOutTags[cloneTag] {
			return fmt.Errorf("egress list outbound tag collision: %s", cloneTag)
		}
		existingOutTags[cloneTag] = true
		clone := cloneOutboundConfig(out)
		clone.Tag = cloneTag
		if err := applyOutboundNetwork(&clone, bindNetwork); err != nil {
			return err
		}
		if markBound {
			sockopt(&clone).Mark = hostnet.ListEgressMark
		}
		addedOutbounds = append(addedOutbounds, clone)
		boundOutbounds[out.Tag] = cloneTag
		if doc.accessOrigins != nil {
			origin, ok := doc.accessOrigins[out.Tag]
			if !ok {
				return errors.New("egress list access outbound origin missing")
			}
			doc.accessOrigins[cloneTag] = origin
		}
	}
	doc.Outbounds = append(doc.Outbounds, addedOutbounds...)

	existingBalTags := make(map[string]bool, len(doc.Routing.Balancers))
	balancersByTag := make(map[string]balancerConfig, len(doc.Routing.Balancers))
	for _, bal := range doc.Routing.Balancers {
		existingBalTags[bal.Tag] = true
		balancersByTag[bal.Tag] = bal
	}
	boundBalancers := make(map[string]string)
	var addedBalancers []balancerConfig
	var addedObservatory []string

	ensureBoundBalancer := func(tag string) (string, bool, error) {
		if bound, ok := boundBalancers[tag]; ok {
			return bound, true, nil
		}
		bal, ok := balancersByTag[tag]
		if !ok {
			return "", false, nil
		}
		changed := false
		selectors := make([]string, len(bal.Selector))
		var newSubjects []string
		for i, member := range bal.Selector {
			if boundMember, ok := boundOutbounds[member]; ok {
				selectors[i] = boundMember
				newSubjects = append(newSubjects, boundMember)
				changed = true
			} else {
				selectors[i] = member
			}
		}
		fallback := bal.FallbackTag
		if boundFallback, ok := boundOutbounds[fallback]; ok {
			fallback = boundFallback
			changed = true
		}
		if !changed {
			return "", false, nil
		}
		cloneTag := bal.Tag + egressListBoundSuffix
		if existingBalTags[cloneTag] {
			return "", false, fmt.Errorf("egress list balancer tag collision: %s", cloneTag)
		}
		existingBalTags[cloneTag] = true
		addedBalancers = append(addedBalancers, balancerConfig{
			Tag:         cloneTag,
			Selector:    selectors,
			FallbackTag: fallback,
			Strategy:    bal.Strategy,
		})
		boundBalancers[tag] = cloneTag
		addedObservatory = append(addedObservatory, newSubjects...)
		return cloneTag, true, nil
	}

	policyNames := make(map[string]string, len(state.Policies))
	for _, p := range state.Policies {
		policyNames[p.ID] = p.Name
	}

	rules := make([]route, 0, len(doc.Routing.Rules))
	for _, r := range doc.Routing.Rules {
		if isProbeRule(r) {
			rules = append(rules, r)
			continue
		}
		var boundTarget target
		var matched bool
		if r.OutboundTag != "" {
			if boundTag, ok := boundOutbounds[r.OutboundTag]; ok {
				boundTarget = target{Outbound: boundTag}
				matched = true
			}
		} else if r.BalancerTag != "" {
			boundTag, ok, err := ensureBoundBalancer(r.BalancerTag)
			if err != nil {
				return err
			}
			if ok {
				boundTarget = target{Balancer: boundTag}
				matched = true
			}
		}
		if !matched {
			rules = append(rules, r)
			continue
		}
		if len(listDomains) > 0 && len(r.Domain) > 0 || len(listIPs) > 0 && len(r.IP) > 0 {
			class := desiredstate.EgressConflictDomain
			if !(len(listDomains) > 0 && len(r.Domain) > 0) {
				class = desiredstate.EgressConflictIP
			}
			return &desiredstate.EgressListXrayConflictError{Conflicts: []desiredstate.EgressListConflict{{PolicyID: r.RuleTag, Class: class}}}
		}
		var listedTarget, fallbackTarget target
		switch state.Network.OutboundSourceMode {
		case desiredstate.EgressModeOnlyListed:
			listedTarget = boundTarget
			fallbackTarget = target{Outbound: r.OutboundTag, Balancer: r.BalancerTag}
		case desiredstate.EgressModeExceptListed:
			listedTarget = target{Outbound: r.OutboundTag, Balancer: r.BalancerTag}
			fallbackTarget = boundTarget
		default:
			return fmt.Errorf("invalid outbound source mode %q", state.Network.OutboundSourceMode)
		}
		if len(listDomains) > 0 {
			domRule := cloneRoute(r)
			domRule.Domain = append([]string(nil), listDomains...)
			assignTarget(&domRule, listedTarget)
			rules = append(rules, domRule)
		}
		if len(listIPs) > 0 {
			ipRule := cloneRoute(r)
			ipRule.IP = append([]string(nil), listIPs...)
			assignTarget(&ipRule, listedTarget)
			rules = append(rules, ipRule)
		}
		assignTarget(&r, fallbackTarget)
		rules = append(rules, r)
	}

	doc.Routing.Rules = rules
	doc.Routing.Balancers = append(doc.Routing.Balancers, addedBalancers...)
	if doc.Observatory != nil && len(addedObservatory) > 0 {
		for _, subject := range addedObservatory {
			if !slices.Contains(doc.Observatory.SubjectSelector, subject) {
				doc.Observatory.SubjectSelector = append(doc.Observatory.SubjectSelector, subject)
			}
		}
	}
	return nil
}

func egressListBoundTag(tag string, isSelector bool) string {
	if isSelector {
		// Native selectors match prefixes. A cloned member must not start with
		// the original member's tag, and must retain the _access prefix so
		// WireGuard per-outbound stats queries continue to match it.
		return egressListSelectorPrefix + tag
	}
	return tag + egressListBoundSuffix
}

func cloneEgressList(src *desiredstate.EgressList) *desiredstate.EgressList {
	if src == nil {
		return nil
	}
	return &desiredstate.EgressList{
		Domains:  append([]string(nil), src.Domains...),
		Suffixes: append([]string(nil), src.Suffixes...),
		Keywords: append([]string(nil), src.Keywords...),
		CIDRs:    append([]string(nil), src.CIDRs...),
		RuleSets: append([]desiredstate.RuleSet(nil), src.RuleSets...),
	}
}

func cloneOutboundConfig(out outboundConfig) outboundConfig {
	clone := out
	if out.Stream != nil {
		streamCopy := *out.Stream
		if out.Stream.Sockopt != nil {
			sockoptCopy := *out.Stream.Sockopt
			streamCopy.Sockopt = &sockoptCopy
		}
		clone.Stream = &streamCopy
	}
	return clone
}

func cloneRoute(r route) route {
	clone := r
	if r.InboundTag != nil {
		clone.InboundTag = append([]string(nil), r.InboundTag...)
	}
	if r.Domain != nil {
		clone.Domain = append([]string(nil), r.Domain...)
	}
	if r.IP != nil {
		clone.IP = append([]string(nil), r.IP...)
	}
	if r.User != nil {
		clone.User = append([]string(nil), r.User...)
	}
	if r.Source != nil {
		clone.Source = append([]string(nil), r.Source...)
	}
	return clone
}

func isProbeRule(r route) bool {
	for _, tag := range r.InboundTag {
		if strings.HasPrefix(tag, "_probe_") {
			return true
		}
	}
	return false
}
