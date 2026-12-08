package proxy

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"proxycontrol/internal/panel/node"
	"proxycontrol/pkg/contracts/desiredstate"
)

// Owner decision 2026-12-08: deleting a server removes or rewrites the
// configuration that only made sense with it instead of refusing the deletion.
//
//   - Removed: outbounds on the server or pointing at it or at its deleted
//     inbounds, its outbound groups, proxy chains through it or ending in a
//     removed object, outbound groups left without members, policies that target
//     a removed object or the server's egress, policies scoped to this server
//     alone, and server egress groups left without servers or a name pattern.
//   - Rewritten: a policy scoped to more servers loses this one; a server egress
//     group loses it; an inbound whose default outbound is removed blocks; a
//     backup target that is removed is cleared and the failure becomes Block.
//
// Block keeps the users' traffic off the real address of another server. The
// servers whose configuration changed show unpublished changes.
type nodeReferencePlan struct {
	nodeID         string
	outbounds      map[string]node.DeletionInbound
	groups         map[string]node.DeletionInbound
	chains         map[string]string
	policies       map[string]string
	egressGroups   map[string]string
	scopePolicies  map[string]string
	egressMembers  map[string]string
	blockInbounds  map[string]string
	backupOutbound map[string]string
	backupGroup    map[string]string
	backupChain    map[string]string
	backupPolicy   map[string]string
}

const (
	changeScope   = "从生效范围中移除这台服务器"
	changeMembers = "从服务器列表中移除这台服务器"
	changeDefault = "默认出站已删除，改为阻断"
	changeBackup  = "备用目标已删除，失败时改为阻断"
)

func (s *Service) planNodeReferences(ctx context.Context, nodeID string, p relayDeletionPlan) (nodeReferencePlan, error) {
	plan := nodeReferencePlan{nodeID: nodeID, outbounds: map[string]node.DeletionInbound{}, groups: map[string]node.DeletionInbound{}, chains: map[string]string{}, policies: map[string]string{}, egressGroups: map[string]string{}, scopePolicies: map[string]string{}, egressMembers: map[string]string{}, blockInbounds: map[string]string{}, backupOutbound: map[string]string{}, backupGroup: map[string]string{}, backupChain: map[string]string{}, backupPolicy: map[string]string{}}
	db := s.Repository.Database
	inbounds := map[string]bool{}
	for key := range p.removed {
		if id, ok := strings.CutPrefix(key, "inbound:"); ok {
			inbounds[id] = true
		}
	}
	// gone answers whether a deletion in either plan removes the object.
	gone := func(id string) bool {
		_, outbound := plan.outbounds[id]
		_, group := plan.groups[id]
		_, chain := plan.chains[id]
		return outbound || group || chain || inbounds[id] || p.removed["outbound:"+id] || p.removed["chain:"+id]
	}
	named := func(query string, args []any, add func(id, name, nodeName string)) error {
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name, nodeName string
			if err := rows.Scan(&id, &name, &nodeName); err != nil {
				return err
			}
			add(id, name, nodeName)
		}
		return rows.Err()
	}
	addOutbound := func(id, name, nodeName string) {
		if !p.removed["outbound:"+id] {
			plan.outbounds[id] = node.DeletionInbound{ID: id, Name: name, NodeName: nodeName}
		}
	}
	if err := named("SELECT o.id,o.name,n.name FROM outbounds o JOIN nodes n ON n.id=o.node_id WHERE o.node_id=?1 OR o.target_node_id=?1", []any{nodeID}, addOutbound); err != nil {
		return plan, err
	}
	for _, id := range sortedDeletionKeys(inbounds) {
		if err := named("SELECT o.id,o.name,n.name FROM outbounds o JOIN nodes n ON n.id=o.node_id WHERE o.target_inbound_id=?", []any{id}, addOutbound); err != nil {
			return plan, err
		}
	}
	if err := named("SELECT g.id,g.name,n.name FROM outbound_groups g JOIN nodes n ON n.id=g.node_id WHERE g.node_id=?", []any{nodeID}, func(id, name, nodeName string) {
		plan.groups[id] = node.DeletionInbound{ID: id, Name: name, NodeName: nodeName}
	}); err != nil {
		return plan, err
	}
	// Chains and groups depend on each other's removal; repeat until stable.
	for {
		before := len(plan.chains) + len(plan.groups)
		rows, err := db.QueryContext(ctx, "SELECT id,name,node_ids_json,final_outbound_id FROM proxy_chains")
		if err != nil {
			return plan, err
		}
		type chainRow struct{ id, name, nodes, final string }
		chains := []chainRow{}
		for rows.Next() {
			var c chainRow
			if err := rows.Scan(&c.id, &c.name, &c.nodes, &c.final); err != nil {
				rows.Close()
				return plan, err
			}
			chains = append(chains, c)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return plan, err
		}
		rows.Close()
		for _, c := range chains {
			if _, ok := plan.chains[c.id]; ok || p.removed["chain:"+c.id] {
				continue
			}
			var nodes []string
			if err := json.Unmarshal([]byte(c.nodes), &nodes); err != nil {
				return plan, err
			}
			remove := slices.Contains(nodes, nodeID) || gone(c.final)
			if !remove {
				hops, err := db.QueryContext(ctx, "SELECT source_node_id,target_node_id,outbound_id,target_inbound_id FROM proxy_chain_hops WHERE chain_id=?", c.id)
				if err != nil {
					return plan, err
				}
				for hops.Next() {
					var source, target, outbound, inbound string
					if err := hops.Scan(&source, &target, &outbound, &inbound); err != nil {
						hops.Close()
						return plan, err
					}
					if source == nodeID || target == nodeID || gone(outbound) || inbounds[inbound] {
						remove = true
					}
				}
				err = hops.Err()
				hops.Close()
				if err != nil {
					return plan, err
				}
			}
			if remove {
				plan.chains[c.id] = c.name
			}
		}
		members, err := db.QueryContext(ctx, "SELECT g.id,g.name,n.name,m.outbound_id FROM outbound_group_members m JOIN outbound_groups g ON g.id=m.group_id JOIN nodes n ON n.id=g.node_id ORDER BY g.id")
		if err != nil {
			return plan, err
		}
		type groupRow struct {
			name, nodeName string
			all            bool
		}
		groups := map[string]*groupRow{}
		for members.Next() {
			var id, name, nodeName, outbound string
			if err := members.Scan(&id, &name, &nodeName, &outbound); err != nil {
				members.Close()
				return plan, err
			}
			if groups[id] == nil {
				groups[id] = &groupRow{name: name, nodeName: nodeName, all: true}
			}
			if !gone(outbound) {
				groups[id].all = false
			}
		}
		err = members.Err()
		members.Close()
		if err != nil {
			return plan, err
		}
		for id, g := range groups {
			if _, ok := plan.groups[id]; !ok && g.all {
				plan.groups[id] = node.DeletionInbound{ID: id, Name: g.name, NodeName: g.nodeName}
			}
		}
		if before == len(plan.chains)+len(plan.groups) {
			break
		}
	}
	// Server egress groups come before policies: a group left without servers
	// takes its policies with it.
	rows, err := db.QueryContext(ctx, "SELECT id,name,name_pattern,server_ids_json FROM server_egress_groups ORDER BY id")
	if err != nil {
		return plan, err
	}
	for rows.Next() {
		var id, name, pattern, raw string
		if err := rows.Scan(&id, &name, &pattern, &raw); err != nil {
			rows.Close()
			return plan, err
		}
		var servers []string
		if err := json.Unmarshal([]byte(raw), &servers); err != nil {
			rows.Close()
			return plan, err
		}
		if !slices.Contains(servers, nodeID) {
			continue
		}
		if len(servers) == 1 && pattern == "" {
			plan.egressGroups[id] = name
		} else {
			plan.egressMembers[id] = name
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return plan, err
	}
	rows, err = db.QueryContext(ctx, "SELECT id,name,scope_json,action_json FROM policies ORDER BY id")
	if err != nil {
		return plan, err
	}
	for rows.Next() {
		var id, name, rawScope, rawAction string
		if err := rows.Scan(&id, &name, &rawScope, &rawAction); err != nil {
			rows.Close()
			return plan, err
		}
		var scope desiredstate.Scope
		var action desiredstate.Action
		if err := json.Unmarshal([]byte(rawScope), &scope); err != nil {
			rows.Close()
			return plan, err
		}
		if err := json.Unmarshal([]byte(rawAction), &action); err != nil {
			rows.Close()
			return plan, err
		}
		_, egressGroupGone := plan.egressGroups[action.TargetID]
		scoped := slices.Contains(scope.NodeIDs, nodeID)
		switch {
		case (action.Type == "Outbound" || action.Type == "OutboundGroup" || action.Type == "ProxyChain") && gone(action.TargetID),
			action.Type == "ServerEgress" && action.TargetID == nodeID,
			action.Type == "ServerEgressGroup" && egressGroupGone,
			// An empty scope means every server: never empty it, remove the policy.
			scoped && len(scope.NodeIDs) == 1 && len(scope.GroupIDs) == 0:
			plan.policies[id] = name
		case scoped:
			plan.scopePolicies[id] = name
		}
		if _, removed := plan.policies[id]; !removed && action.BackupID != "" && gone(action.BackupID) {
			plan.backupPolicy[id] = name
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return plan, err
	}
	backups := func(query string, skip func(string) bool, into map[string]string) error {
		return named(query, nil, func(id, name, target string) {
			if !skip(id) && gone(target) {
				into[id] = name
			}
		})
	}
	if err := backups("SELECT id,name,backup_outbound_id FROM outbounds WHERE backup_outbound_id<>''", gone, plan.backupOutbound); err != nil {
		return plan, err
	}
	if err := backups("SELECT id,name,backup_outbound_id FROM outbound_groups WHERE backup_outbound_id<>''", gone, plan.backupGroup); err != nil {
		return plan, err
	}
	if err := backups("SELECT id,name,backup_target_id FROM proxy_chains WHERE backup_target_id<>''", gone, plan.backupChain); err != nil {
		return plan, err
	}
	if err := named("SELECT i.id,n.name||' · '||i.name,i.default_outbound FROM inbounds i JOIN nodes n ON n.id=i.node_id WHERE i.default_outbound NOT IN ('direct','block')", nil, func(id, name, target string) {
		if !inbounds[id] && gone(strings.TrimPrefix(target, "chain:")) {
			plan.blockInbounds[id] = name
		}
	}); err != nil {
		return plan, err
	}
	return plan, nil
}

// removedKeys marks the node blockers this plan resolves.
func (plan nodeReferencePlan) removedKeys(into map[string]bool) {
	for id := range plan.outbounds {
		into["outbound:"+id] = true
		into["outbound_target:"+id] = true
	}
	for id := range plan.groups {
		into["outbound_group:"+id] = true
	}
	for id := range plan.chains {
		into["proxy_chain:"+id] = true
	}
	for _, set := range []map[string]string{plan.policies, plan.scopePolicies} {
		for id := range set {
			into["policy:"+id] = true
			into["server_egress_policy:"+id] = true
		}
	}
	for _, set := range []map[string]string{plan.egressGroups, plan.egressMembers} {
		for id := range set {
			into["server_egress_group:"+id] = true
		}
	}
	for id := range plan.blockInbounds {
		into["inbound:"+id] = true
	}
	for id := range plan.backupOutbound {
		into["outbound:"+id] = true
	}
	for id := range plan.backupGroup {
		into["outbound_group:"+id] = true
	}
	for id := range plan.backupChain {
		into["proxy_chain:"+id] = true
	}
}

func (plan nodeReferencePlan) preview(impact *node.DeletionImpact) {
	inbounds := func(set map[string]node.DeletionInbound) []node.DeletionInbound {
		out := []node.DeletionInbound{}
		for _, id := range sortedDeletionKeys(set) {
			out = append(out, set[id])
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].NodeName+out[i].Name < out[j].NodeName+out[j].Name })
		return out
	}
	items := func(set map[string]string) []node.DeletionItem {
		out := []node.DeletionItem{}
		for _, id := range sortedDeletionKeys(set) {
			out = append(out, node.DeletionItem{ID: id, Name: set[id]})
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out
	}
	impact.Outbounds = inbounds(plan.outbounds)
	impact.OutboundGroups = inbounds(plan.groups)
	impact.ProxyChains = items(plan.chains)
	impact.Policies = items(plan.policies)
	impact.ServerEgressGroups = items(plan.egressGroups)
	for _, change := range []struct {
		kind, text string
		set        map[string]string
	}{
		{"policy", changeScope, plan.scopePolicies},
		{"server_egress_group", changeMembers, plan.egressMembers},
		{"inbound", changeDefault, plan.blockInbounds},
		{"outbound", changeBackup, plan.backupOutbound},
		{"outbound_group", changeBackup, plan.backupGroup},
		{"proxy_chain", changeBackup, plan.backupChain},
		{"policy", changeBackup, plan.backupPolicy},
	} {
		for _, item := range items(change.set) {
			impact.Changes = append(impact.Changes, node.DeletionChange{Kind: change.kind, ID: item.ID, Name: item.Name, Change: change.text})
		}
	}
}

// apply rewrites and removes the planned objects. It runs after the deletion
// guards were checked and before the relay deletion removes the inbounds, so no
// foreign key is left pointing at a deleted row.
func (plan nodeReferencePlan) apply(ctx context.Context, tx *sql.Tx) error {
	exec := func(query string, args ...any) error { _, err := tx.ExecContext(ctx, query, args...); return err }
	at := timestamp()
	for _, id := range sortedDeletionKeys(plan.policies) {
		if err := exec("DELETE FROM policies WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.scopePolicies) {
		if err := exec("UPDATE policies SET scope_json=json_set(scope_json,'$.node_ids',json((SELECT json_group_array(value) FROM (SELECT value FROM json_each(policies.scope_json,'$.node_ids') WHERE value<>?1 ORDER BY key)))),updated_at=?2 WHERE id=?3", plan.nodeID, at, id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.backupPolicy) {
		if _, removed := plan.policies[id]; removed {
			continue
		}
		if err := exec("UPDATE policies SET action_json=json_set(json_remove(action_json,'$.backup_id'),'$.failover','Block'),updated_at=? WHERE id=?", at, id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.egressGroups) {
		if err := exec("DELETE FROM server_egress_groups WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.egressMembers) {
		if err := exec("UPDATE server_egress_groups SET server_ids_json=(SELECT json_group_array(value) FROM (SELECT value FROM json_each(server_egress_groups.server_ids_json) WHERE value<>?1 ORDER BY key)) WHERE id=?2", plan.nodeID, id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.blockInbounds) {
		if err := exec("UPDATE inbounds SET default_outbound='block' WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.backupOutbound) {
		if err := exec("UPDATE outbounds SET failure_policy='Block',failure_policy_v2='Block',backup_outbound_id='' WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.backupGroup) {
		if err := exec("UPDATE outbound_groups SET failure_policy='Block',failure_policy_v2='Block',backup_outbound_id='' WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.backupChain) {
		if err := exec("UPDATE proxy_chains SET failure_policy='Block',failure_policy_v2='Block',backup_target_id='' WHERE id=?", id); err != nil {
			return err
		}
	}
	for _, id := range sortedDeletionKeys(plan.groups) {
		if err := exec("DELETE FROM outbound_groups WHERE id=?", id); err != nil {
			return err
		}
	}
	objects := []CanvasRemoveObject{}
	for _, id := range sortedDeletionKeys(plan.chains) {
		objects = append(objects, CanvasRemoveObject{CanvasTunnelObject: CanvasTunnelObject{Kind: "chain", ID: id}})
	}
	for _, id := range sortedDeletionKeys(plan.outbounds) {
		if err := exec("DELETE FROM outbound_group_members WHERE outbound_id=?", id); err != nil {
			return err
		}
		objects = append(objects, CanvasRemoveObject{CanvasTunnelObject: CanvasTunnelObject{Kind: "outbound", ID: id}})
	}
	return deleteCanvasCleanupObjects(ctx, tx, objects)
}
