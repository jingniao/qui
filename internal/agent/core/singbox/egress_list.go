package singbox

import (
	"errors"
	"fmt"
	"strings"

	"proxycontrol/internal/agent/collector"
	"proxycontrol/internal/agent/hostnet"
	"proxycontrol/pkg/contracts/desiredstate"
	policy "proxycontrol/pkg/contracts/policy"
)

const egressListBoundSuffix = "_list_bound"

// applyEgressList clones listed direct outbounds with the node's core source
// binding (and ListEgressMark when a server-wide enforced source is set) and
// inserts sing-box logical route rules before every non-probe routing rule
// targeting those outbounds or a urltest/selector group containing them.
// route.final is treated as a catch-all rule by appending a list rule at the
// end of route.rules. Inbound egress clones (~egress~) are left untouched
// because inbound egress IP takes priority.
func applyEgressList(doc *document, state desiredstate.State, options renderOptions) error {
	if state.Network == nil || !state.Network.OutboundListed() {
		return nil
	}
	if state.Network.OutboundSourceIP == "" {
		return errors.New("outbound source list mode requires an outbound source IP")
	}
	var invert bool
	switch state.Network.OutboundSourceMode {
	case desiredstate.EgressModeOnlyListed:
		invert = false
	case desiredstate.EgressModeExceptListed:
		invert = true
	default:
		return fmt.Errorf("invalid outbound source mode %q", state.Network.OutboundSourceMode)
	}
	list := cloneEgressList(state.Network.OutboundSourceList)
	if err := policy.ValidateEgressList(list, false); err != nil {
		return err
	}
	if list.Empty() {
		return errors.New("outbound source list mode requires a non-empty list")
	}

	listed := make(map[string]bool)
	for _, id := range state.ListedDirectOutbounds() {
		listed[id] = true
	}
	if len(listed) == 0 {
		return nil
	}

	var compiledList route
	if err := compileAddressMatchers(doc, &compiledList, list.Domains, list.Suffixes, list.Keywords, list.CIDRs, list.RuleSets, options); err != nil {
		return err
	}
	listCond := buildEgressListCondition(compiledList, invert)
	bindNetwork := desiredstate.Network{
		OutboundSourceIP:  state.Network.OutboundSourceIP,
		OutboundInterface: state.Network.OutboundInterface,
	}
	binder, err := newEgressBinder(doc, listed, egressListBoundSuffix, bindNetwork, hostSourceForced(state))
	if err != nil {
		return err
	}

	rules := make([]route, 0, len(doc.Route.Rules))
	for _, r := range doc.Route.Rules {
		if isProbeRule(r) || r.Outbound == "" || (r.Action != "" && r.Action != "route") {
			rules = append(rules, r)
			continue
		}
		boundTag, err := binder.boundTarget(r.Outbound)
		if err != nil {
			return err
		}
		if boundTag == "" {
			rules = append(rules, r)
			continue
		}
		boundOrigin, boundCandidates := binder.boundOrigins(r, boundTag)
		inserted := buildEgressListRule(r, listCond, boundTag, boundOrigin, boundCandidates)
		rules = append(rules, inserted, r)
	}

	if doc.Route.Final != "" {
		boundTag, err := binder.boundTarget(doc.Route.Final)
		if err != nil {
			return err
		}
		if boundTag != "" {
			var finalOrigin collector.Exit
			var finalCandidates map[string]collector.Exit
			if grp, ok := binder.groupsByTag[doc.Route.Final]; ok {
				groupID := strings.TrimPrefix(doc.Route.Final, "_panel_group_")
				finalOrigin = collector.Exit{ID: groupID, NativeTag: boundTag, Protocol: collector.EgressGroupProtocol, LogDomain: true}
				finalCandidates = make(map[string]collector.Exit, len(grp.Outbounds))
				outProto := make(map[string]string, len(state.Outbounds))
				for _, out := range state.Outbounds {
					outProto[out.ID] = out.Protocol
				}
				for _, memberTag := range grp.Outbounds {
					tag := memberTag
					if boundMember := binder.outbounds[memberTag]; boundMember != "" {
						tag = boundMember
					}
					finalCandidates[tag] = collector.Exit{ID: memberTag, NativeTag: tag, Protocol: outProto[memberTag], LogDomain: true}
				}
			} else {
				finalOrigin = collector.Exit{ID: doc.Route.Final, NativeTag: boundTag, Protocol: "direct", LogDomain: true}
			}
			inserted := buildEgressListRule(route{}, listCond, boundTag, finalOrigin, finalCandidates)
			rules = append(rules, inserted)
		}
	}

	doc.Route.Rules = rules
	return nil
}

func hostSourceForced(state desiredstate.State) bool {
	return state.Network != nil && (state.Network.HostSourceIPv4 != "" || state.Network.HostSourceIPv6 != "")
}

type egressBinder struct {
	doc         *document
	suffix      string
	source      string
	tags        map[string]bool
	outbounds   map[string]string
	groupsByTag map[string]outbound
	boundGroups map[string]string
}

func newEgressBinder(doc *document, targets map[string]bool, suffix string, network desiredstate.Network, mark bool) (*egressBinder, error) {
	b := &egressBinder{
		doc: doc, suffix: suffix, source: network.OutboundSourceIP,
		tags: make(map[string]bool), outbounds: make(map[string]string),
		groupsByTag: make(map[string]outbound), boundGroups: make(map[string]string),
	}
	for _, out := range doc.Outbounds {
		b.tags[out.Tag] = true
		if out.egressSourceIP == "" && (out.Type == "urltest" || out.Type == "selector") {
			b.groupsByTag[out.Tag] = out
		}
	}
	for _, ep := range doc.Endpoints {
		b.tags[ep.Tag] = true
	}
	for _, out := range doc.Outbounds {
		if out.egressSourceIP != "" || out.Type != "direct" || !targets[out.Tag] {
			continue
		}
		clone := out
		clone.Tag += suffix
		clone.egressSourceIP = b.source
		if b.tags[clone.Tag] {
			return nil, fmt.Errorf("egress list outbound tag collision: %s", clone.Tag)
		}
		if err := applyOutboundNetwork(&clone, network); err != nil {
			return nil, err
		}
		if mark {
			clone.RoutingMark = hostnet.ListEgressMark
		}
		b.tags[clone.Tag] = true
		b.outbounds[out.Tag] = clone.Tag
		doc.Outbounds = append(doc.Outbounds, clone)
	}
	return b, nil
}

func (b *egressBinder) boundTarget(tag string) (string, error) {
	if bound := b.outbounds[tag]; bound != "" {
		return bound, nil
	}
	if bound := b.boundGroups[tag]; bound != "" {
		return bound, nil
	}
	group, ok := b.groupsByTag[tag]
	if !ok {
		return "", nil
	}
	members := append([]string(nil), group.Outbounds...)
	changed := false
	for i, member := range members {
		if bound := b.outbounds[member]; bound != "" {
			members[i] = bound
			changed = true
		}
	}
	if !changed {
		return "", nil
	}
	group.Tag += b.suffix
	group.egressSourceIP = b.source
	group.Outbounds = members
	if b.tags[group.Tag] {
		return "", fmt.Errorf("egress list group tag collision: %s", group.Tag)
	}
	b.tags[group.Tag] = true
	b.boundGroups[tag] = group.Tag
	b.doc.Outbounds = append(b.doc.Outbounds, group)
	return group.Tag, nil
}

func (b *egressBinder) boundOrigins(r route, tag string) (collector.Exit, map[string]collector.Exit) {
	origin := r.origin
	origin.NativeTag = tag
	if r.candidates == nil {
		return origin, nil
	}
	candidates := make(map[string]collector.Exit, len(r.candidates))
	for member, exit := range r.candidates {
		if bound := b.outbounds[member]; bound != "" {
			member, exit.NativeTag = bound, bound
		}
		candidates[member] = exit
	}
	return origin, candidates
}

// buildEgressListCondition combines each non-empty address matcher category
// with OR semantics so inline entries and native rule_set entries always act as
// alternatives even when a rule set contains multiple headless rules.
func buildEgressListCondition(compiled route, invert bool) route {
	var branches []route
	if len(compiled.Domain) > 0 {
		branches = append(branches, route{Domain: append([]string(nil), compiled.Domain...)})
	}
	if len(compiled.Suffix) > 0 {
		branches = append(branches, route{Suffix: append([]string(nil), compiled.Suffix...)})
	}
	if len(compiled.Keywords) > 0 {
		branches = append(branches, route{Keywords: append([]string(nil), compiled.Keywords...)})
	}
	if len(compiled.Regex) > 0 {
		branches = append(branches, route{Regex: append([]string(nil), compiled.Regex...)})
	}
	if len(compiled.CIDR) > 0 {
		branches = append(branches, route{CIDR: append([]string(nil), compiled.CIDR...)})
	}
	if len(compiled.RuleSet) > 0 {
		branches = append(branches, route{RuleSet: append([]string(nil), compiled.RuleSet...)})
	}
	if len(branches) == 1 {
		branch := branches[0]
		branch.Invert = invert
		return branch
	}
	return route{
		Type:   "logical",
		Mode:   "or",
		Rules:  branches,
		Invert: invert,
	}
}

func buildEgressListRule(r route, listCond route, boundTag string, boundOrigin collector.Exit, boundCandidates map[string]collector.Exit) route {
	rMatch, hasMatch := extractRouteMatch(r)
	if !hasMatch {
		inserted := cloneRoute(listCond)
		inserted.Action = "route"
		inserted.Outbound = boundTag
		inserted.origin = boundOrigin
		inserted.candidates = boundCandidates
		return inserted
	}
	return route{
		Type:       "logical",
		Mode:       "and",
		Rules:      []route{rMatch, cloneRoute(listCond)},
		Action:     "route",
		Outbound:   boundTag,
		origin:     boundOrigin,
		candidates: boundCandidates,
	}
}

func extractRouteMatch(r route) (route, bool) {
	m := route{
		Type:      r.Type,
		Mode:      r.Mode,
		Invert:    r.Invert,
		Inbound:   append([]string(nil), r.Inbound...),
		AuthUser:  append([]string(nil), r.AuthUser...),
		Domain:    append([]string(nil), r.Domain...),
		Suffix:    append([]string(nil), r.Suffix...),
		Keywords:  append([]string(nil), r.Keywords...),
		Regex:     append([]string(nil), r.Regex...),
		CIDR:      append([]string(nil), r.CIDR...),
		RuleSet:   append([]string(nil), r.RuleSet...),
		Ports:     append([]uint16(nil), r.Ports...),
		PortRange: append([]string(nil), r.PortRange...),
		Network:   append([]string(nil), r.Network...),
	}
	if len(r.Rules) > 0 {
		m.Rules = make([]route, len(r.Rules))
		for i, sub := range r.Rules {
			m.Rules[i] = cloneRoute(sub)
		}
	}
	has := m.Type == "logical" && len(m.Rules) > 0 ||
		len(m.Inbound) > 0 ||
		len(m.AuthUser) > 0 ||
		len(m.Domain) > 0 ||
		len(m.Suffix) > 0 ||
		len(m.Keywords) > 0 ||
		len(m.Regex) > 0 ||
		len(m.CIDR) > 0 ||
		len(m.RuleSet) > 0 ||
		len(m.Ports) > 0 ||
		len(m.PortRange) > 0 ||
		len(m.Network) > 0
	return m, has
}

func cloneRoute(r route) route {
	clone := r
	if r.Rules != nil {
		clone.Rules = make([]route, len(r.Rules))
		for i, sub := range r.Rules {
			clone.Rules[i] = cloneRoute(sub)
		}
	}
	if r.Inbound != nil {
		clone.Inbound = append([]string(nil), r.Inbound...)
	}
	if r.AuthUser != nil {
		clone.AuthUser = append([]string(nil), r.AuthUser...)
	}
	if r.Domain != nil {
		clone.Domain = append([]string(nil), r.Domain...)
	}
	if r.Suffix != nil {
		clone.Suffix = append([]string(nil), r.Suffix...)
	}
	if r.Keywords != nil {
		clone.Keywords = append([]string(nil), r.Keywords...)
	}
	if r.Regex != nil {
		clone.Regex = append([]string(nil), r.Regex...)
	}
	if r.CIDR != nil {
		clone.CIDR = append([]string(nil), r.CIDR...)
	}
	if r.RuleSet != nil {
		clone.RuleSet = append([]string(nil), r.RuleSet...)
	}
	if r.Ports != nil {
		clone.Ports = append([]uint16(nil), r.Ports...)
	}
	if r.PortRange != nil {
		clone.PortRange = append([]string(nil), r.PortRange...)
	}
	if r.Network != nil {
		clone.Network = append([]string(nil), r.Network...)
	}
	return clone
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

func isProbeRule(r route) bool {
	for _, tag := range r.Inbound {
		if strings.HasPrefix(tag, "_panel_probe_") {
			return true
		}
	}
	return false
}
