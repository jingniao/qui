package node

import (
	"errors"
	"fmt"
)

// Rule set purposes (service_sets.purpose). Routing sets serve node policies,
// client policy rules and subscription RULE-SET providers; egress list sets
// serve the core outbound list, the server host list and inbound egress lists.
const (
	ServicePurposeRouting    = "routing"
	ServicePurposeEgressList = "egress_list"
)

var ErrServicePurposeMismatch = errors.New("service_set_purpose_mismatch")
var ErrServiceSetHostListIncompatible = errors.New("service_set_host_list_incompatible")

// ServicePurposeMismatch names the rule set whose purpose (its actual one)
// does not fit the referrer.
func ServicePurposeMismatch(name, purpose string) error {
	if purpose == ServicePurposeEgressList {
		return &CapabilityError{Err: ErrServicePurposeMismatch, Message: fmt.Sprintf("规则集「%s」是出口名单规则集，不能用于分流", name)}
	}
	return &CapabilityError{Err: ErrServicePurposeMismatch, Message: fmt.Sprintf("规则集「%s」是分流规则集，不能用于出口名单", name)}
}
