package policy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"proxycontrol/internal/panel/node"
	"proxycontrol/pkg/contracts/desiredstate"
)

// DescribeEgressConflict turns an Xray egress list conflict into the refusal
// shown to the Owner: server, inbound and policy names, and each side's entries
// of the conflicting class as stored (hand-written entries and rule set names).
func (s *Service) DescribeEgressConflict(ctx context.Context, nodeID string, conflict *desiredstate.EgressListXrayConflictError) error {
	n, err := s.Nodes.Get(ctx, nodeID)
	if err != nil {
		return err
	}
	native := s.nodeNative(ctx, nodeID)
	setNames := func(class string, ids []string) ([]string, error) {
		names := make([]string, 0, len(ids))
		for _, id := range ids {
			set, err := s.Repository.Service(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("rule set %s: %w", id, err)
			}
			var expanded desiredstate.EgressList
			if err := s.appendServiceSet(ctx, set, native, &expanded); err != nil {
				return nil, fmt.Errorf("rule set %s: %w", id, err)
			}
			domains, ips := expanded.ConditionClasses()
			if (class == desiredstate.EgressConflictDomain && domains) || (class == desiredstate.EgressConflictIP && ips) {
				names = append(names, set.Name)
			}
		}
		return names, nil
	}
	listItems := func(class string, list node.StoredEgressList) ([]string, error) {
		names, err := setNames(class, list.ServiceIDs)
		if err != nil {
			return nil, err
		}
		return node.EgressConflictItems(class, list.Domains, list.Suffixes, list.Keywords, list.CIDRs, names), nil
	}
	details := make([]node.EgressConflictDetail, 0, len(conflict.Conflicts))
	for _, c := range conflict.Conflicts {
		d := node.EgressConflictDetail{Conflict: c, Server: n.Name}
		if c.InboundID == "" {
			if d.ListItems, err = listItems(c.Class, n.OutboundSourceList); err != nil {
				return err
			}
		} else {
			var mode, raw string
			err := s.Repository.Database.QueryRowContext(ctx, "SELECT name,egress_source_mode,egress_source_list_json FROM inbounds WHERE id=?", c.InboundID).Scan(&d.InboundName, &mode, &raw)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("inbound %s: %w", c.InboundID, ErrNotFound)
			}
			if err != nil {
				return err
			}
			d.InboundMode = node.DBToEgressMode(mode)
			list, err := node.DecodeStoredEgressList(raw)
			if err != nil {
				return err
			}
			if d.ListItems, err = listItems(c.Class, list); err != nil {
				return err
			}
		}
		if c.PolicyID == "" {
			if d.OtherItems, err = listItems(c.Class, n.OutboundSourceList); err != nil {
				return err
			}
		} else {
			record, err := s.Repository.Get(ctx, c.PolicyID)
			if err != nil {
				return fmt.Errorf("policy %s: %w", c.PolicyID, err)
			}
			d.PolicyName = record.Name
			names, err := setNames(c.Class, record.Match.ServiceIDs)
			if err != nil {
				return err
			}
			d.OtherItems = node.EgressConflictItems(c.Class, record.Match.Domains, record.Match.Suffixes, record.Match.Keywords, record.Match.CIDRs, names)
		}
		details = append(details, d)
	}
	return node.EgressConflictError(details)
}
