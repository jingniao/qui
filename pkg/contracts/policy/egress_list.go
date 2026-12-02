package policy

import (
	"errors"
	"net/netip"
	"proxycontrol/pkg/contracts/desiredstate"
	"strings"
)

// ValidateEgressList checks and normalizes an expanded egress list in place.
// Host lists accept only exact domains and IP/CIDR entries within the host
// limits. Other lists also accept wildcard domains from rule sets, suffixes,
// keywords and native rule sets within the expanded policy limits.
func ValidateEgressList(list *desiredstate.EgressList, host bool) error {
	return validateEgressList(list, host, !host)
}

// ValidateInlineEgressList validates hand-written core and inbound list
// entries. Wildcards can be supplied through a rule set.
func ValidateInlineEgressList(list *desiredstate.EgressList) error {
	return validateEgressList(list, false, false)
}

func validateEgressList(list *desiredstate.EgressList, host, wildcard bool) error {
	if list == nil {
		return errors.New("egress list is required")
	}
	if host {
		if len(list.Suffixes) > 0 || len(list.Keywords) > 0 || len(list.RuleSets) > 0 {
			return errors.New("host egress list allows only exact domains and IP/CIDR entries")
		}
		if list.Count() > desiredstate.MaxHostListEntries {
			return errors.New("host egress list exceeds entry limit")
		}
		if len(list.Domains) > desiredstate.MaxHostListDomains {
			return errors.New("host egress list exceeds domain limit")
		}
	} else {
		if list.Count() > MaxExpandedMatchers || len(list.RuleSets) > desiredstate.MaxPolicyRuleSets {
			return ErrMatcherLimit
		}
		for _, set := range list.RuleSets {
			if err := desiredstate.ValidateRuleSet(set); err != nil {
				return err
			}
		}
	}
	for index, value := range list.Domains {
		domain, err := Domain(value, wildcard)
		if err != nil {
			return err
		}
		list.Domains[index] = domain
	}
	for index, value := range list.Suffixes {
		domain, err := Domain(strings.TrimPrefix(value, "."), false)
		if err != nil {
			return err
		}
		list.Suffixes[index] = domain
	}
	for index, value := range list.Keywords {
		kw, err := Keyword(value)
		if err != nil {
			return err
		}
		list.Keywords[index] = kw
	}
	for index, value := range list.CIDRs {
		if prefix, err := netip.ParsePrefix(value); err == nil {
			list.CIDRs[index] = prefix.Masked().String()
		} else if address, err := netip.ParseAddr(value); err == nil {
			list.CIDRs[index] = address.String()
		} else {
			return errors.New("invalid IP/CIDR")
		}
	}
	return nil
}
