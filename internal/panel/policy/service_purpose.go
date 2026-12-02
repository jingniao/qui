package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"proxycontrol/internal/panel/node"
	"proxycontrol/pkg/contracts/desiredstate"
	shared "proxycontrol/pkg/contracts/policy"
)

var ErrServicePurposeMismatch = node.ErrServicePurposeMismatch

// listReferences reports whether a stored egress list JSON references the rule set.
func listReferences(listJSON, serviceID string) (bool, error) {
	var list struct {
		ServiceIDs []string `json:"serviceIds"`
	}
	if err := json.Unmarshal([]byte(listJSON), &list); err != nil {
		return false, err
	}
	return slices.Contains(list.ServiceIDs, serviceID), nil
}

// inboundListReferences lists the inbounds of live servers whose egress list
// references the rule set, whatever their mode.
func inboundListReferences(ctx context.Context, tx *sql.Tx, serviceID string) ([]InboundReference, error) {
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.name,n.id,n.name,i.egress_source_list_json FROM inbounds i JOIN nodes n ON n.id=i.node_id
		WHERE coalesce(n.deleted_at,'')='' ORDER BY n.created_at,n.id,i.created_at,i.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []InboundReference{}
	for rows.Next() {
		var ref InboundReference
		var listJSON string
		if err := rows.Scan(&ref.ID, &ref.Name, &ref.NodeID, &ref.NodeName, &listJSON); err != nil {
			return nil, err
		}
		listed, err := listReferences(listJSON, serviceID)
		if err != nil {
			return nil, err
		}
		if listed {
			refs = append(refs, ref)
		}
	}
	return refs, rows.Err()
}

// hostListCompatibleTx refuses an egress list rule set referenced by a server
// host list once it carries suffix or keyword entries or external sources: the
// host list is matched by nftables, which knows exact domains and CIDRs only.
func hostListCompatibleTx(ctx context.Context, tx *sql.Tx, serviceID string, servers []NodeReference) error {
	var incompatible int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM service_set_entries WHERE service_id=? AND kind IN ('suffix','keyword'))
		+ (SELECT count(*) FROM service_set_sources WHERE service_id=?)`, serviceID, serviceID).Scan(&incompatible); err != nil {
		return err
	}
	if incompatible == 0 {
		return nil
	}
	names := make([]string, 0, len(servers))
	for _, server := range servers {
		names = append(names, "「"+server.Name+"」")
	}
	return &node.CapabilityError{Err: node.ErrServiceSetHostListIncompatible, Message: fmt.Sprintf("服务器%s的出站名单引用了这个规则集，服务器出站名单只支持精确域名和 IP", strings.Join(names, "、"))}
}

// uniqueStrings drops repeated values, keeping the first occurrence's order.
func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := values[:0]
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

// ResolveInboundEgressList expands an inbound egress list the way
// ResolveNetwork expands the core outbound list: hand-written entries plus each
// rule set, with native sources when every user core of the node reads them.
func (s *Service) ResolveInboundEgressList(ctx context.Context, n node.Node, stored node.StoredEgressList) (*desiredstate.EgressList, error) {
	list := stored.Desired()
	if len(stored.ServiceIDs) > 0 {
		native := s.nodeNative(ctx, n.ID)
		for _, id := range stored.ServiceIDs {
			if err := s.expandServiceSet(ctx, id, native, list); err != nil {
				return nil, err
			}
		}
	}
	if list.Empty() {
		return nil, ErrEgressListEmpty
	}
	if err := shared.ValidateEgressList(list, false); err != nil {
		return nil, err
	}
	return list, nil
}
