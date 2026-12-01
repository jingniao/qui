package node

import (
	"errors"
	"net"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/policy"
)

// maxHostListStatusDomains matches the Agent's per-list heartbeat cap.
const maxHostListStatusDomains = 64

// validateSourceAddressStatus checks the Agent's report of configured outbound
// sources missing on its host. Old Agents omit it; the panel only displays it.
func validateSourceAddressStatus(status *pb.SourceAddressStatus) error {
	if status == nil {
		return nil
	}
	if status.Revision < 0 {
		return errors.New("invalid source status revision")
	}
	if status.Error != "" {
		if status.Error != "source_check_failed" || len(status.Missing) > 0 {
			return errors.New("invalid source status error")
		}
		return nil
	}
	// One entry per configured binding; generous so a large node never has its
	// whole heartbeat refused.
	if len(status.Missing) > 1024 {
		return errors.New("too many missing sources")
	}
	for _, issue := range status.Missing {
		if issue.Address != "" && net.ParseIP(issue.Address) == nil || len(issue.Interface) > 64 || len(issue.OwnerId) > 128 {
			return errors.New("invalid missing source")
		}
		owned := issue.OwnerId != ""
		switch issue.Kind {
		case "host_source":
			if owned || issue.Address == "" || issue.Interface != "" {
				return errors.New("invalid missing host source")
			}
		case "inbound_egress":
			if !owned || issue.Address == "" || issue.Interface != "" {
				return errors.New("invalid missing inbound egress")
			}
		case "core_source":
			if owned || issue.Address == "" && issue.Interface == "" {
				return errors.New("invalid missing core source")
			}
		case "outbound_source":
			if !owned || issue.Address == "" && issue.Interface == "" {
				return errors.New("invalid missing outbound source")
			}
		default:
			return errors.New("unknown missing source kind")
		}
	}
	return nil
}

// validateHostListStatus checks the Agent's report of server destination list
// domains awaiting or failing DNS resolution. Old Agents and nodes without a
// server destination list omit it; the panel only displays it.
func validateHostListStatus(status *pb.HostListStatus) error {
	if status == nil {
		return nil
	}
	if status.Revision < 0 {
		return errors.New("invalid host list status revision")
	}
	if len(status.Pending) > maxHostListStatusDomains || len(status.Failed) > maxHostListStatusDomains {
		return errors.New("too many host list status domains")
	}
	for _, domain := range status.Pending {
		if _, err := policy.Domain(domain, false); err != nil {
			return errors.New("invalid host list pending domain")
		}
	}
	for _, domain := range status.Failed {
		if _, err := policy.Domain(domain, false); err != nil {
			return errors.New("invalid host list failed domain")
		}
	}
	return nil
}
