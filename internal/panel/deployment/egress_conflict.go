package deployment

import (
	"context"
	"database/sql"
	"errors"

	"proxycontrol/internal/panel/node"
	"proxycontrol/pkg/contracts/desiredstate"
)

// describeStateEgressConflict explains an Xray egress list conflict found
// while a stored revision is validated (a rollback, for example). Only the
// revision is at hand, so the entries are the published, expanded ones and rule
// sets are not named; publishing from the drafts names them instead.
func describeStateEgressConflict(ctx context.Context, tx *sql.Tx, state desiredstate.State, server string, err error) error {
	var conflict *desiredstate.EgressListXrayConflictError
	if !errors.As(err, &conflict) {
		return err
	}
	inbounds := make(map[string]desiredstate.Inbound, len(state.Inbounds))
	for _, in := range state.Inbounds {
		inbounds[in.ID] = in
	}
	policies := make(map[string]desiredstate.Policy, len(state.Policies))
	for _, p := range state.Policies {
		policies[p.ID] = p
	}
	listItems := func(class string, list *desiredstate.EgressList) []string {
		if list == nil {
			return nil
		}
		return node.EgressConflictItems(class, list.Domains, list.Suffixes, list.Keywords, list.CIDRs, nil)
	}
	var coreList *desiredstate.EgressList
	if state.Network != nil {
		coreList = state.Network.OutboundSourceList
	}
	details := make([]node.EgressConflictDetail, 0, len(conflict.Conflicts))
	for _, c := range conflict.Conflicts {
		d := node.EgressConflictDetail{Conflict: c, Server: server}
		if c.InboundID == "" {
			d.ListItems = listItems(c.Class, coreList)
		} else {
			if err := tx.QueryRowContext(ctx, "SELECT coalesce((SELECT name FROM inbounds WHERE id=?),?)", c.InboundID, c.InboundID).Scan(&d.InboundName); err != nil {
				return err
			}
			d.InboundMode = inbounds[c.InboundID].EgressSourceMode
			d.ListItems = listItems(c.Class, inbounds[c.InboundID].EgressSourceList)
		}
		if c.PolicyID == "" {
			d.OtherItems = listItems(c.Class, coreList)
		} else {
			p := policies[c.PolicyID]
			d.PolicyName = p.Name
			d.OtherItems = node.EgressConflictItems(c.Class, p.Match.Domains, p.Match.Suffixes, p.Match.Keywords, p.Match.CIDRs, nil)
		}
		details = append(details, d)
	}
	return node.EgressConflictError(details)
}
