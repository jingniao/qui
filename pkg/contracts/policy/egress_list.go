package policy

import (
	"errors"
	"net/netip"
	"proxycontrol/pkg/contracts/desiredstate"
	"strings"
)

// ValidateEgressList checks and normalizes an egress destination list in place.
// Host lists accept only exact domains and IP/CIDR entries within the host
// limits; node lists also accept suffixes, keywords and native rule sets within
// the expanded policy limits.
func ValidateEgressList(list *desiredstate.EgressList, host bool) error {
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
		domain, err := Domain(value, false)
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
