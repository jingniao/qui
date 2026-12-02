package singbox

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"proxycontrol/pkg/contracts/desiredstate"
	policy "proxycontrol/pkg/contracts/policy"
)

const inboundEgressListSuffix = "~inlist~"

func applyInboundEgressList(doc *document, state desiredstate.State, options renderOptions) error {
	var listed []desiredstate.Inbound
	for _, in := range state.Inbounds {
		if in.Enabled && in.EgressListed() {
			listed = append(listed, in)
		}
	}
	if len(listed) == 0 {
		return nil
	}
	targets := make(map[string]bool)
	for _, id := range state.InboundListedDirectOutbounds() {
		targets[id] = true
	}
	if len(targets) == 0 {
		return nil
	}
	slices.SortFunc(listed, func(a, b desiredstate.Inbound) int { return strings.Compare(a.ID, b.ID) })
	mark := hostSourceForced(state)
	variants := make([][]route, len(doc.Route.Rules))
	for index, in := range listed {
		list := cloneEgressList(in.EgressSourceList)
		if err := policy.ValidateEgressList(list, false); err != nil {
			return fmt.Errorf("inbound %s egress list: %w", in.ID, err)
		}
		if list.Empty() {
			return errors.New("inbound egress list mode requires a non-empty list")
		}
		var compiled route
		if err := compileAddressMatchers(doc, &compiled, list.Domains, list.Suffixes, list.Keywords, list.CIDRs, list.RuleSets, options); err != nil {
			return err
		}
		binding := desiredstate.Network{OutboundSourceIP: in.EgressSourceIP}
		binder, err := newEgressBinder(doc, targets, inboundEgressListSuffix+strconv.Itoa(index), binding, mark)
		if err != nil {
			return err
		}
		scope := route{Inbound: []string{in.ID}}
		condition := route{Type: "logical", Mode: "and", Rules: []route{scope, buildEgressListCondition(compiled, false)}}
		for i, r := range doc.Route.Rules {
			if isProbeRule(r) || r.Outbound == "" || (r.Action != "" && r.Action != "route") ||
				(len(r.Inbound) > 0 && !slices.Contains(r.Inbound, in.ID)) {
				continue
			}
			bound, err := binder.boundTarget(r.Outbound)
			if err != nil {
				return err
			}
			if bound == "" {
				continue
			}
			origin, candidates := binder.boundOrigins(r, bound)
			switch in.EgressSourceMode {
			case desiredstate.EgressModeOnlyListed:
				variants[i] = append(variants[i], buildEgressListRule(r, condition, bound, origin, candidates))
			case desiredstate.EgressModeExceptListed:
				// Listed traffic reaches the original target through the server's
				// core list, which is applied to these routes afterwards.
				variants[i] = append(variants[i],
					buildEgressListRule(r, condition, r.Outbound, r.origin, r.candidates),
					buildEgressListRule(r, scope, bound, origin, candidates))
			}
		}
	}
	rules := make([]route, 0, len(doc.Route.Rules))
	for i, r := range doc.Route.Rules {
		rules = append(rules, variants[i]...)
		rules = append(rules, r)
	}
	doc.Route.Rules = rules
	return nil
}
