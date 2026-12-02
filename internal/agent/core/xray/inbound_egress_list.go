package xray

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"proxycontrol/pkg/contracts/desiredstate"
	shared "proxycontrol/pkg/contracts/policy"
)

const inboundEgressListSuffix = "~inlist~"

// applyInboundEgressList renders listed inbound egress IPs. For each enabled
// listed inbound (by ID, index k) the direct freedom outbounds are cloned as
// <tag>~inlist~<k> bound to the inbound's IP, and every non-probe rule that
// applies to the inbound and reaches one of them gets variants inserted before
// it, restricted to the inbound:
//
//   - only_listed: rule + list domains → clone, rule + list IPs → clone;
//   - except_listed: rule + list domains → original target, rule + list IPs →
//     original target, rule → clone.
//
// The original rule stays, so unselected connections keep the server settings;
// applyEgressList later splices the core outbound list into the rules that
// still reach the original targets, including the except_listed variants. It
// runs before applyOutboundSource, which binds the clones by egressSourceIP.
func applyInboundEgressList(doc *configDocument, state desiredstate.State) error {
	var listed []desiredstate.Inbound
	xrayInbounds := map[string]bool{}
	for _, in := range state.Inbounds {
		if in.Enabled && in.EgressListed() {
			listed = append(listed, in)
			xrayInbounds[in.ID] = true
		}
	}
	if len(listed) == 0 {
		return nil
	}
	if err := desiredstate.EgressListXrayConflicts(state, true, xrayInbounds); err != nil {
		return err
	}
	slices.SortFunc(listed, func(a, b desiredstate.Inbound) int { return strings.Compare(a.ID, b.ID) })
	targets := make(map[string]bool)
	for _, id := range state.InboundListedDirectOutbounds() {
		targets[id] = true
	}
	if len(targets) == 0 {
		return nil
	}
	mark := hostSourceForced(state)
	for index, in := range listed {
		list := cloneEgressList(in.EgressSourceList)
		if err := shared.ValidateEgressList(list, false); err != nil {
			return fmt.Errorf("inbound %s egress list: %w", in.ID, err)
		}
		if list.Empty() {
			return errors.New("inbound egress list mode requires a non-empty list")
		}
		listDomains, listIPs := compileAddressMatchers(list.Domains, list.Suffixes, list.Keywords, list.CIDRs, list.RuleSets)
		suffix := inboundEgressListSuffix + strconv.Itoa(index)
		source := in.EgressSourceIP
		binder, err := newEgressBinder(doc, targets, func(clone *outboundConfig) error {
			clone.egressSourceIP = source
			return nil
		}, mark, func(tag string, selector bool) string {
			if selector {
				// Same rule as egressListBoundTag: keep the _access prefix and
				// never start with the original member's tag.
				return "_access_inlist_selector~" + strconv.Itoa(index) + "_" + tag
			}
			return tag + suffix
		}, suffix)
		if err != nil {
			return err
		}
		rules := make([]route, 0, len(doc.Routing.Rules))
		for _, r := range doc.Routing.Rules {
			if isProbeRule(r) || len(r.InboundTag) > 0 && !slices.Contains(r.InboundTag, in.ID) {
				rules = append(rules, r)
				continue
			}
			bound, matched, err := binder.boundTarget(r)
			if err != nil {
				return err
			}
			if !matched {
				rules = append(rules, r)
				continue
			}
			if err := spliceConflict(in.ID, r, listDomains, listIPs); err != nil {
				return err
			}
			original := target{Outbound: r.OutboundTag, Balancer: r.BalancerTag}
			listedTarget := bound
			switch in.EgressSourceMode {
			case desiredstate.EgressModeOnlyListed:
			case desiredstate.EgressModeExceptListed:
				listedTarget = original
			default:
				return fmt.Errorf("invalid inbound egress source mode %q", in.EgressSourceMode)
			}
			variant := func(domains, ips []string, selected target) route {
				v := cloneRoute(r)
				v.InboundTag = []string{in.ID}
				if domains != nil {
					v.Domain = append([]string(nil), domains...)
				}
				if ips != nil {
					v.IP = append([]string(nil), ips...)
				}
				assignTarget(&v, selected)
				return v
			}
			if len(listDomains) > 0 {
				rules = append(rules, variant(listDomains, nil, listedTarget))
			}
			if len(listIPs) > 0 {
				rules = append(rules, variant(nil, listIPs, listedTarget))
			}
			if in.EgressSourceMode == desiredstate.EgressModeExceptListed {
				rules = append(rules, variant(nil, nil, bound))
			}
			rules = append(rules, r)
		}
		doc.Routing.Rules = rules
		binder.finish()
	}
	return nil
}
