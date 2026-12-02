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
// clones (~egress~, ~inlist~) are left untouched because the inbound egress IP
// takes priority.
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

	bindNetwork := desiredstate.Network{
		OutboundSourceIP:  state.Network.OutboundSourceIP,
		OutboundInterface: state.Network.OutboundInterface,
	}
	binder, err := newEgressBinder(doc, listed, func(clone *outboundConfig) error {
		return applyOutboundNetwork(clone, bindNetwork)
	}, hostSourceForced(state), egressListBoundTag, egressListBoundSuffix)
	if err != nil {
		return err
	}

	rules := make([]route, 0, len(doc.Routing.Rules))
	for _, r := range doc.Routing.Rules {
		if isProbeRule(r) {
			rules = append(rules, r)
			continue
		}
		boundTarget, matched, err := binder.boundTarget(r)
		if err != nil {
			return err
		}
		if !matched {
			rules = append(rules, r)
			continue
		}
		if err := spliceConflict("", r, listDomains, listIPs); err != nil {
			return err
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
	binder.finish()
	return nil
}

// hostSourceForced reports whether a server-wide enforced source is set, so
// rebound clones must carry ListEgressMark to pass the enforcement.
func hostSourceForced(state desiredstate.State) bool {
	return state.Network != nil && (state.Network.HostSourceIPv4 != "" || state.Network.HostSourceIPv6 != "")
}

// spliceConflict refuses a rule that already matches the class (domain or IP)
// the list would add: one Xray rule cannot require two domain sets, or two IP
// sets, at once. The panel reports these before publication; this is the
// renderer's own check.
func spliceConflict(inboundID string, r route, listDomains, listIPs []string) error {
	var conflicts []desiredstate.EgressListConflict
	if len(listDomains) > 0 && len(r.Domain) > 0 {
		conflicts = append(conflicts, desiredstate.EgressListConflict{InboundID: inboundID, PolicyID: r.RuleTag, Class: desiredstate.EgressConflictDomain})
	}
	if len(listIPs) > 0 && len(r.IP) > 0 {
		conflicts = append(conflicts, desiredstate.EgressListConflict{InboundID: inboundID, PolicyID: r.RuleTag, Class: desiredstate.EgressConflictIP})
	}
	if len(conflicts) == 0 {
		return nil
	}
	return &desiredstate.EgressListXrayConflictError{Conflicts: conflicts}
}

// egressBinder clones the freedom outbounds whose source is a target, and the
// balancers that use them, so a rule can be redirected to a rebound copy.
type egressBinder struct {
	doc              *configDocument
	boundOutbounds   map[string]string
	balancersByTag   map[string]balancerConfig
	existingBalTags  map[string]bool
	boundBalancers   map[string]string
	addedBalancers   []balancerConfig
	addedObservatory []string
	balancerSuffix   string
}

// newEgressBinder appends the outbound clones to doc. Outbounds that already
// carry an inbound egress source are never cloned again. configure binds a
// clone's source; mark adds ListEgressMark; outTag names a clone (selector
// members keep an _access prefix and never start with the original tag).
func newEgressBinder(doc *configDocument, targets map[string]bool, configure func(*outboundConfig) error, mark bool, outTag func(tag string, selector bool) string, balancerSuffix string) (*egressBinder, error) {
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
	b := &egressBinder{
		doc:             doc,
		boundOutbounds:  make(map[string]string),
		balancersByTag:  make(map[string]balancerConfig, len(doc.Routing.Balancers)),
		existingBalTags: make(map[string]bool, len(doc.Routing.Balancers)),
		boundBalancers:  make(map[string]string),
		balancerSuffix:  balancerSuffix,
	}
	var added []outboundConfig
	for _, out := range doc.Outbounds {
		if out.egressSourceIP != "" || out.Protocol != "freedom" || !targets[out.sourceID] {
			continue
		}
		cloneTag := outTag(out.Tag, selectorTags[out.Tag])
		if existingOutTags[cloneTag] {
			return nil, fmt.Errorf("egress list outbound tag collision: %s", cloneTag)
		}
		existingOutTags[cloneTag] = true
		clone := cloneOutboundConfig(out)
		clone.Tag = cloneTag
		if err := configure(&clone); err != nil {
			return nil, err
		}
		if mark {
			sockopt(&clone).Mark = hostnet.ListEgressMark
		}
		added = append(added, clone)
		b.boundOutbounds[out.Tag] = cloneTag
		if doc.accessOrigins != nil {
			origin, ok := doc.accessOrigins[out.Tag]
			if !ok {
				return nil, errors.New("egress list access outbound origin missing")
			}
			doc.accessOrigins[cloneTag] = origin
		}
	}
	doc.Outbounds = append(doc.Outbounds, added...)
	for _, bal := range doc.Routing.Balancers {
		b.existingBalTags[bal.Tag] = true
		b.balancersByTag[bal.Tag] = bal
	}
	return b, nil
}

// boundTarget returns the rebound copy of a rule's outbound or balancer, and
// false when the rule reaches no target.
func (b *egressBinder) boundTarget(r route) (target, bool, error) {
	if r.OutboundTag != "" {
		if boundTag, ok := b.boundOutbounds[r.OutboundTag]; ok {
			return target{Outbound: boundTag}, true, nil
		}
		return target{}, false, nil
	}
	if r.BalancerTag != "" {
		boundTag, ok, err := b.ensureBoundBalancer(r.BalancerTag)
		if err != nil || !ok {
			return target{}, false, err
		}
		return target{Balancer: boundTag}, true, nil
	}
	return target{}, false, nil
}

func (b *egressBinder) ensureBoundBalancer(tag string) (string, bool, error) {
	if bound, ok := b.boundBalancers[tag]; ok {
		return bound, true, nil
	}
	bal, ok := b.balancersByTag[tag]
	if !ok {
		return "", false, nil
	}
	changed := false
	selectors := make([]string, len(bal.Selector))
	var newSubjects []string
	for i, member := range bal.Selector {
		if boundMember, ok := b.boundOutbounds[member]; ok {
			selectors[i] = boundMember
			newSubjects = append(newSubjects, boundMember)
			changed = true
		} else {
			selectors[i] = member
		}
	}
	fallback := bal.FallbackTag
	if boundFallback, ok := b.boundOutbounds[fallback]; ok {
		fallback = boundFallback
		changed = true
	}
	if !changed {
		return "", false, nil
	}
	cloneTag := bal.Tag + b.balancerSuffix
	if b.existingBalTags[cloneTag] {
		return "", false, fmt.Errorf("egress list balancer tag collision: %s", cloneTag)
	}
	b.existingBalTags[cloneTag] = true
	b.addedBalancers = append(b.addedBalancers, balancerConfig{
		Tag:         cloneTag,
		Selector:    selectors,
		FallbackTag: fallback,
		Strategy:    bal.Strategy,
	})
	b.boundBalancers[tag] = cloneTag
	b.addedObservatory = append(b.addedObservatory, newSubjects...)
	return cloneTag, true, nil
}

// finish appends the balancer clones and lets the observatory probe their
// rebound members.
func (b *egressBinder) finish() {
	b.doc.Routing.Balancers = append(b.doc.Routing.Balancers, b.addedBalancers...)
	if b.doc.Observatory != nil {
		for _, subject := range b.addedObservatory {
			if !slices.Contains(b.doc.Observatory.SubjectSelector, subject) {
				b.doc.Observatory.SubjectSelector = append(b.doc.Observatory.SubjectSelector, subject)
			}
		}
	}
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
