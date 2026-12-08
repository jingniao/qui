package proxy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strconv"
	"strings"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/subscription/source/published"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/release"
)

type PublishSelection struct {
	TunnelIDs []string `json:"tunnelIds"`
	RuleIDs   []string `json:"ruleIds"`
}
type PublishListener struct {
	Port    int    `json:"port"`
	Network string `json:"network"`
	Purpose string `json:"purpose"`
}
type PublishChange struct {
	Action string `json:"action"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
}
type PublishServer struct {
	NodeID    string            `json:"nodeId"`
	NodeName  string            `json:"nodeName"`
	Order     int               `json:"order"`
	Listeners []PublishListener `json:"listeners"`
	Routes    []string          `json:"routes"`
	Changes   []PublishChange   `json:"changes"`
}
type PublishConflict struct {
	NodeID string `json:"nodeId"`
	Port   int    `json:"port"`
	UsedBy string `json:"usedBy"`
}
type PublishPlan struct {
	InstallGost []GostInstallNode `json:"installGost"`
	OK          bool              `json:"ok"`
	Message     string            `json:"message,omitempty"`
	Servers     []PublishServer   `json:"servers"`
	Conflicts   []PublishConflict `json:"conflicts"`
	Warnings    []string          `json:"warnings"`
}
type GostInstallNode struct {
	NodeID string `json:"nodeId"`
	Name   string `json:"name"`
}

func classifyTunnelGost(n node.Node, required uint32) (string, error) {
	fail := func(reason string) (string, error) {
		return "", tunnelFail("capability", 409, "服务器 "+n.Name+" "+reason)
	}
	if !n.Enabled || n.DeletedAt != "" {
		return fail("不可用")
	}
	if node.CoreSelectionIsBlocked(n, "gost") {
		return fail("GOST 组件正在添加或移除中")
	}
	core := node.SelectedCore(n.Capabilities, "gost")
	if core != nil {
		if !core.ForwardInboundSupported || core.GostContractVersion < required {
			return fail(fmt.Sprintf("GOST 契约不足，需要契约 %d，请升级 Agent", required))
		}
		return "ok", nil
	}
	if !n.GostCoreSupported {
		return fail("Agent 不支持 GOST，请先升级 Agent")
	}
	parts := strings.Split(n.OS, "/")
	if len(parts) != 2 || !release.CoreAssetMatches("gost", parts[0], parts[1], "gost_3.3.2_linux_amd64.tar.gz") {
		return fail("GOST 仅支持 linux/amd64")
	}
	if !n.Capabilities.GetMultiCoreSupported() {
		return fail("Agent 未协商多核心支持，请升级 Agent")
	}
	return "needs_install", nil
}

type PublishServerResult struct {
	NodeID   string `json:"nodeId"`
	NodeName string `json:"nodeName"`
	Revision *int64 `json:"revision"`
	Status   string `json:"status"`
	Message  string `json:"message,omitempty"`
}
type PublishResult struct {
	Status        string                `json:"status"`
	GostRemovable []GostInstallNode     `json:"gostRemovable"`
	BatchID       string                `json:"batchId,omitempty"`
	Servers       []PublishServerResult `json:"servers"`
}

// TunnelDeployer uses the same deployment batches as canvas, but waits for their
// terminal results before advancing the captured business-object versions.
type TunnelDeployer interface {
	CheckTunnelPublicationNodes(context.Context, *sql.Tx, []string) error
	PublishTunnels(context.Context, string, string, string, []NodeSnapshot) (CanvasPublishResult, error)
	TunnelPublicationResult(context.Context, string) (CanvasPublishResult, error)
	GostRemovable(context.Context, string) (bool, error)
}
type managedInbound struct {
	owner PortOwner
	input InboundInput
	id    string
}
type tunnelPublication struct {
	relays       map[string]published.Relay
	view         PublishPlan
	tunnels      []Tunnel
	rules        []TunnelRule
	desired      []managedInbound
	previous     []managedInbound
	relayTargets map[string]string
}

func (r *Repository) managedBy(ctx context.Context, inboundID string) (*PortOwner, error) {
	if inboundID == "" {
		return nil, nil
	}
	var o PortOwner
	err := r.Database.QueryRowContext(ctx, `SELECT o.owner_kind,o.owner_id,coalesce(t.name,r.name,'') FROM tunnel_objects o LEFT JOIN tunnels t ON o.owner_kind='tunnel' AND t.id=o.owner_id LEFT JOIN tunnel_rules r ON o.owner_kind='rule' AND r.id=o.owner_id WHERE o.object_kind='inbound' AND o.object_id=?`, inboundID).Scan(&o.Kind, &o.ID, &o.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &o, err
}
func (r *Repository) refuseManagedInbound(ctx context.Context, inboundID string) error {
	if inboundID != "" {
		var managed bool
		if err := r.Database.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM server_egress_relays WHERE inbound_id=?)", inboundID).Scan(&managed); err != nil {
			return err
		}
		if managed {
			return tunnelFail("managed_by_tunnel", 409, "该入站由节点策略的服务器出站管理")
		}
	}
	o, err := r.managedBy(ctx, inboundID)
	if err != nil {
		return err
	}
	if o != nil {
		return tunnelFail("managed_by_tunnel", 409, "该入站由隧道管理，请在隧道或规则中修改")
	}
	return nil
}
func (r *Repository) managedInbounds(ctx context.Context, owner PortOwner) ([]managedInbound, error) {
	rows, err := r.Database.QueryContext(ctx, "SELECT object_id FROM tunnel_objects WHERE owner_kind=? AND owner_id=? ORDER BY object_id", owner.Kind, owner.ID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var objectID string
		if err = rows.Scan(&objectID); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, objectID)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	result := []managedInbound{}
	for _, objectID := range ids {
		in, e := r.Inbound(ctx, objectID, true)
		if e != nil {
			return nil, e
		}
		result = append(result, managedInbound{owner: owner, id: objectID, input: inboundInputOf(in, in.DefaultOutbound)})
	}
	return result, nil
}

func (s *Service) PlanTunnels(ctx context.Context, selection PublishSelection) (PublishPlan, error) {
	s.canvasMu.Lock()
	defer s.canvasMu.Unlock()
	p, err := s.buildTunnelPublication(ctx, selection)
	return p.view, err
}

func (s *Service) buildTunnelPublication(ctx context.Context, selection PublishSelection) (tunnelPublication, error) {
	p := tunnelPublication{view: PublishPlan{OK: true, InstallGost: []GostInstallNode{}, Servers: []PublishServer{}, Conflicts: []PublishConflict{}, Warnings: []string{}}}
	r := s.Repository
	selectedT := map[string]bool{}
	selectedR := map[string]bool{}
	for _, tid := range selection.TunnelIDs {
		selectedT[tid] = true
	}
	for _, rid := range selection.RuleIDs {
		selectedR[rid] = true
	}
	if len(selectedT)+len(selectedR) == 0 {
		return p, tunnelFail("invalid", 400, "请选择隧道或规则")
	}
	// Include all rules of a selected tunnel: edits may change its entry and every
	// rule's next-hop credentials. Publishing only its listeners would break them.
	allRules, err := r.storedTunnelRules(ctx, "", "")
	if err != nil {
		return p, err
	}
	for _, rule := range allRules {
		if rule.TunnelID != nil && selectedT[*rule.TunnelID] {
			selectedR[rule.ID] = true
		}
	}
	for _, rid := range selection.RuleIDs {
		rule, e := r.TunnelRule(ctx, rid)
		if e != nil {
			return p, e
		}
		if rule.TunnelID != nil && !selectedT[*rule.TunnelID] {
			selectedT[*rule.TunnelID] = true
			p.view.Warnings = append(p.view.Warnings, "已自动包含规则依赖的隧道及其规则："+*rule.TunnelName)
		}
	}
	// Deterministic database order rather than map iteration determines plan order.
	tunnels, err := r.Tunnels(ctx)
	if err != nil {
		return p, err
	}
	for _, t := range tunnels {
		if selectedT[t.ID] {
			p.tunnels = append(p.tunnels, t)
			delete(selectedT, t.ID)
		}
	}
	if len(selectedT) > 0 {
		return p, ErrNotFound
	}
	included := map[string]Tunnel{}
	for _, t := range p.tunnels {
		included[t.ID] = t
		// A dirty dependency changes all its rule dialers (especially rotation).
		// Include those rules in the reviewable plan before applying anything.
		if t.DraftVersion != t.PublishedVersion {
			for _, rule := range allRules {
				if rule.TunnelID != nil && *rule.TunnelID == t.ID {
					selectedR[rule.ID] = true
				}
			}
		}
	}
	for _, rule := range allRules {
		if selectedR[rule.ID] {
			if rule.Status != "pending_delete" {
				rule.Target, err = r.deriveTunnelTarget(ctx, r.Database, rule.Target, rule.TunnelID)
				if err != nil {
					return p, err
				}
			}
			p.rules = append(p.rules, rule)
			delete(selectedR, rule.ID)
		}
	}
	if len(selectedR) > 0 {
		return p, ErrNotFound
	}
	p.relays = map[string]published.Relay{}
	for _, rule := range p.rules {
		if rule.Status == "pending_delete" {
			continue
		}
		relay, e := r.relaySnapshot(ctx, r.Database, rule)
		if e != nil {
			return p, e
		}
		relay.RouteNodeIDs = []string{rule.EntryNodeID}
		if rule.TunnelID != nil {
			for _, hop := range included[*rule.TunnelID].Hops {
				relay.RouteNodeIDs = append(relay.RouteNodeIDs, hop.NodeID)
			}
		}
		p.relays[rule.ID] = relay
	}
	servers := map[string]*PublishServer{}
	nodes := []string{}
	before := map[string][]string{}
	addNode := func(nodeID string) error {
		if servers[nodeID] != nil {
			return nil
		}
		n, e := s.Nodes.Get(ctx, nodeID)
		if e != nil {
			return e
		}
		servers[nodeID] = &PublishServer{NodeID: nodeID, NodeName: n.Name, Listeners: []PublishListener{}, Routes: []string{}, Changes: []PublishChange{}}
		nodes = append(nodes, nodeID)
		return nil
	}
	loadOwner := func(o PortOwner) error {
		old, e := r.managedInbounds(ctx, o)
		if e != nil {
			return e
		}
		p.previous = append(p.previous, old...)
		for _, in := range old {
			if e = addNode(in.input.NodeID); e != nil {
				return e
			}
		}
		return nil
	}
	firstHops := map[string]desiredstate.GostHop{}
	for _, t := range p.tunnels {
		owner := PortOwner{Kind: "tunnel", ID: t.ID, Name: t.Name}
		if err = loadOwner(owner); err != nil {
			return p, err
		}
		for i := len(t.Hops) - 1; i >= 0; i-- {
			if err = addNode(t.Hops[i].NodeID); err != nil {
				return p, err
			}
			if i > 0 {
				before[t.Hops[i-1].NodeID] = append(before[t.Hops[i-1].NodeID], t.Hops[i].NodeID)
			}
		}
		route := []string{}
		for _, h := range t.Hops {
			label := h.NodeName
			if h.ListenPort != nil {
				label += fmt.Sprintf(" :%d", *h.ListenPort)
			}
			route = append(route, label)
		}
		for _, h := range t.Hops {
			servers[h.NodeID].Routes = append(servers[h.NodeID].Routes, strings.Join(route, " → "))
		}
		if t.Status == "pending_delete" {
			continue
		}
		material, e := r.openGostMaterial(t.ID, t.sealedMaterial)
		if e != nil {
			return p, tunnelFail("invalid", 409, "隧道凭据不可用，请轮换凭据")
		}
		required := uint32(desiredstate.GostRelayContractVersion)
		if len(t.Hops) == 3 {
			required = desiredstate.GostMiddleContractVersion
			if material.Next == nil {
				return p, tunnelFail("invalid", 409, "三节点隧道需要独立分段凭据，请轮换凭据")
			}
		}
		for _, h := range t.Hops {
			n, e := s.Nodes.Get(ctx, h.NodeID)
			if e != nil {
				return p, e
			}
			classification, e := classifyTunnelGost(n, required)
			if e != nil {
				return p, e
			}
			if classification == "needs_install" {
				found := false
				for _, item := range p.view.InstallGost {
					if item.NodeID == n.ID {
						found = true
					}
				}
				if !found {
					p.view.InstallGost = append(p.view.InstallGost, GostInstallNode{NodeID: n.ID, Name: n.Name})
				}
			}
		}
		var next *desiredstate.GostHop
		for i := len(t.Hops) - 1; i > 0; i-- {
			h := t.Hops[i]
			host := h.ConnectHost
			if host == "" {
				n, e := s.Nodes.Get(ctx, h.NodeID)
				if e != nil {
					return p, e
				}
				host = n.PublicIP
			}
			if host == "" {
				return p, tunnelFail("invalid", 409, "服务器 "+h.NodeName+" 没有公网 IP 或连接地址")
			}
			leg := material
			if i == 2 {
				leg = *material.Next
			}
			relay := canvasRelay{exitNode: h.NodeID, name: "[隧道] " + t.Name + " " + h.Role, port: *h.ListenPort, material: leg}
			in := relay.relayInput(host)
			if next != nil {
				in.Settings.Forward.Hops = []desiredstate.GostHop{*next}
			}
			if err = in.Settings.Forward.ValidateGostContract(required); err != nil {
				return p, err
			}
			p.desired = append(p.desired, managedInbound{owner: owner, input: in})
			hop := relay.hopFor(host)
			next = &hop
		}
		firstHops[t.ID] = *next
	}
	p.relayTargets = make(map[string]string, len(p.rules))
	var previousTargets []string
	for _, rule := range p.rules {
		owner := PortOwner{Kind: "rule", ID: rule.ID, Name: rule.Name}
		if err = loadOwner(owner); err != nil {
			return p, err
		}
		if err = addNode(rule.EntryNodeID); err != nil {
			return p, err
		}
		next := p.relays[rule.ID].InboundID
		p.relayTargets[rule.ID] = next
		var previousInbound, previousNode string
		if err = r.Database.QueryRowContext(ctx, `SELECT coalesce(json_extract(t.published_snapshot,'$.InboundID'),''),coalesce(i.node_id,'')
			FROM tunnel_rules t LEFT JOIN inbounds i ON i.id=json_extract(t.published_snapshot,'$.InboundID') WHERE t.id=?`, rule.ID).Scan(&previousInbound, &previousNode); err != nil {
			return p, err
		}
		if next != previousInbound {
			if next != "" {
				targetNode := rule.Target.NodeID
				if err = addNode(targetNode); err != nil {
					return p, err
				}
				// The new target should accept the credential before its entry
				// switches the forwarding rule. Unlike a tunnel hop this order is
				// only about the switch-over: when the target already has to follow
				// the entry (two rules targeting each other's entries), the rule is
				// published without it and may be briefly interrupted.
				if targetNode != rule.EntryNodeID {
					if publishDependsOn(before, targetNode, rule.EntryNodeID) {
						p.view.Warnings = append(p.view.Warnings, fmt.Sprintf("规则 %s 的入口与目标服务器在本次发布中互相依赖，无法先让目标生效，切换期间该规则可能短暂中断", rule.Name))
					} else {
						before[rule.EntryNodeID] = append(before[rule.EntryNodeID], targetNode)
					}
				}
			}
			if previousNode != "" {
				previousTargets = append(previousTargets, previousNode)
			}
		}
		if rule.Status == "pending_delete" {
			continue
		}
		n, e := s.Nodes.Get(ctx, rule.EntryNodeID)
		if e != nil {
			return p, e
		}
		core := n.Capabilities.GetCoreName()
		if node.SelectedCore(n.Capabilities, "gost") != nil {
			core = "gost"
		}
		if !n.Enabled || n.DeletedAt != "" || node.CoreSelectionIsBlocked(n, core) {
			return p, tunnelFail("capability", 409, "入口服务器不可用或核心正在更新")
		}
		if e = ValidateInboundCore(n.Capabilities, core, "forward"); e != nil {
			return p, tunnelFail("capability", 409, "入口服务器不支持端口转发："+e.Error())
		}
		network := rule.Network
		if network == "both" {
			network = "tcp,udp"
		}
		f := &desiredstate.ForwardSettings{Host: rule.Target.Host, Port: rule.Target.Port, Network: network}
		route := fmt.Sprintf("%s :%d", rule.EntryNodeName, *rule.ListenPort)
		if rule.TunnelID != nil {
			t := included[*rule.TunnelID]
			if t.Status == "pending_delete" {
				return p, tunnelFail("invalid", 409, "规则依赖待删除隧道")
			}
			f.Hops = []desiredstate.GostHop{firstHops[t.ID]}
			core = "gost"
			for _, h := range t.Hops[1:] {
				route += " → " + h.NodeName
			}
		}
		route += " → " + net.JoinHostPort(rule.Target.Host, strconv.Itoa(rule.Target.Port))
		servers[rule.EntryNodeID].Routes = append(servers[rule.EntryNodeID].Routes, route)
		in := InboundInput{Core: core, Name: "[隧道] " + rule.Name, NodeID: rule.EntryNodeID, Protocol: "forward", Listen: "0.0.0.0", Port: *rule.ListenPort, Enabled: rule.Enabled, DefaultOutbound: "direct", AllowedUserIDs: []string{}, Settings: desiredstate.ProtocolSettings{Forward: f}}
		p.desired = append(p.desired, managedInbound{owner: owner, input: in})
	}
	// Targets no longer used by the rule can be cleaned up after forwarding
	// switches, unless they already participate in the path above.
	for _, targetNode := range previousTargets {
		if err = addNode(targetNode); err != nil {
			return p, err
		}
	}
	used := map[string]bool{}
	for i := range p.desired {
		in := &p.desired[i]
		for _, old := range p.previous {
			if old.owner.Kind == in.owner.Kind && old.owner.ID == in.owner.ID && old.input.NodeID == in.input.NodeID {
				in.id = old.id
				used[old.id] = true
				break
			}
		}
		if err = validateGeneratedInbound(in.input); err != nil {
			return p, err
		}
		action := "create"
		if in.id != "" {
			action = "update"
		}
		server := servers[in.input.NodeID]
		changed := true
		for _, old := range p.previous {
			if old.id == in.id && reflect.DeepEqual(old.input, in.input) {
				changed = false
			}
		}
		if changed {
			server.Changes = append(server.Changes, PublishChange{Action: action, Kind: in.owner.Kind, Name: in.input.Name})
		}
		network := "both"
		if in.input.Settings.Forward.Network != "" {
			network = strings.ReplaceAll(in.input.Settings.Forward.Network, "tcp,udp", "both")
		}
		if in.input.Enabled {
			server.Listeners = append(server.Listeners, PublishListener{Port: in.input.Port, Network: network, Purpose: in.input.Name})
		}
		occupied, e := r.portOccupants(ctx, r.Database, in.input.NodeID, []PortOwner{in.owner}, "enabled")
		if e != nil {
			return p, e
		}
		if c := checkPort(in.input.NodeID, in.input.Port, occupied); !c.Free {
			p.view.Conflicts = append(p.view.Conflicts, PublishConflict{NodeID: c.NodeID, Port: c.Port, UsedBy: c.UsedBy.Name})
		}
	}
	for _, old := range p.previous {
		if !used[old.id] {
			servers[old.input.NodeID].Changes = append(servers[old.input.NodeID].Changes, PublishChange{Action: "remove", Kind: old.owner.Kind, Name: old.input.Name})
		}
	}
	ordered, err := canvasPublishOrder(nodes, before)
	if err != nil {
		return p, err
	}
	for i, nodeID := range ordered {
		server := servers[nodeID]
		server.Order = i + 1
		p.view.Servers = append(p.view.Servers, *server)
	}
	p.view.OK = len(p.view.Conflicts) == 0
	if !p.view.OK {
		p.view.Message = "监听端口冲突，请修改后重试"
	}
	return p, nil
}

func (r *Repository) replaceManagedInboundsTx(ctx context.Context, tx *sql.Tx, remove, desired []managedInbound) error {
	keep := map[string]bool{}
	for _, in := range desired {
		keep[in.id] = true
	}
	for _, in := range remove {
		if !keep[in.id] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM inbounds WHERE id=?", in.id); err != nil {
				return err
			}
		}
	}
	for _, in := range desired {
		encoded, e := r.encode(in.input.Settings)
		if e != nil {
			return e
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO inbounds(id,name,node_id,protocol,listen,port,enabled,subscription_visible,internal_relay,default_outbound,allowed_users_json,encrypted_settings,relay_credential_id,created_at,core) VALUES(?,?,?,'forward',?,?,?,0,0,'direct','[]',?,'',?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,listen=excluded.listen,port=excluded.port,enabled=excluded.enabled,encrypted_settings=excluded.encrypted_settings,core=excluded.core`, in.id, in.input.Name, in.input.NodeID, in.input.Listen, in.input.Port, in.input.Enabled, encoded, timestamp(), in.input.Core)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO tunnel_objects(object_kind,object_id,owner_kind,owner_id) VALUES('inbound',?,?,?) ON CONFLICT(object_id) DO NOTHING`, in.id, in.owner.Kind, in.owner.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) PublishTunnels(ctx context.Context, selection PublishSelection, author string, users AccessReader) (PublishResult, error) {
	result := PublishResult{Status: "publishing", Servers: []PublishServerResult{}, GostRemovable: []GostInstallNode{}}
	deploy, ok := s.Deploy.(TunnelDeployer)
	if !ok {
		return result, errors.New("tunnel deployment unavailable")
	}
	s.canvasMu.Lock()
	p, batchID, snapshots, err := s.prepareTunnelPublication(ctx, selection, author, users, deploy)
	s.canvasMu.Unlock()
	if err != nil {
		if batchID != "" {
			err = errors.Join(err, s.abortTunnelPreparation(context.WithoutCancel(ctx), batchID))
		}
		return result, err
	}
	deployed, err := deploy.PublishTunnels(ctx, batchID, tunnelBatchName, author, snapshots)
	result.BatchID = batchID
	work := context.WithoutCancel(ctx)
	if err != nil {
		// A failed start has no remote effects. Once started, only a persisted
		// terminal outcome may restore the objects, even on a status-read error.
		return result, errors.Join(err, s.abortTunnelPreparation(work, batchID))
	}
	finished, err := s.FinalizeTunnelPublication(work, batchID)
	if err != nil {
		return result, err
	}
	if finished {
		deployed, err = deploy.TunnelPublicationResult(work, batchID)
		if err != nil {
			return result, err
		}
	}
	return s.tunnelPublishResult(work, deploy, batchID, tunnelServers(p.view.Servers), deployed, finished)
}

// tunnelBatchName names the deployment batch of every tunnel publication.
const tunnelBatchName = "隧道与规则发布"

func tunnelServers(servers []PublishServer) []GostInstallNode {
	out := make([]GostInstallNode, 0, len(servers))
	for _, server := range servers {
		out = append(out, GostInstallNode{NodeID: server.NodeID, Name: server.NodeName})
	}
	return out
}

// tunnelPublishResult answers the per-server outcome of a started publication,
// in plan order. A finished batch without changed nodes leaves no history.
func (s *Service) tunnelPublishResult(work context.Context, deploy TunnelDeployer, batchID string, servers []GostInstallNode, deployed CanvasPublishResult, finished bool) (PublishResult, error) {
	result := PublishResult{Status: "success", BatchID: batchID, Servers: []PublishServerResult{}, GostRemovable: []GostInstallNode{}}
	if !finished {
		result.Status = "publishing"
	} else if deployed.Status == "rollback_failed" {
		result.Status = "rollback_failed"
	}
	for _, server := range servers {
		item := PublishServerResult{NodeID: server.NodeID, NodeName: server.Name, Status: "unchanged"}
		for _, n := range deployed.Nodes {
			if n.NodeID == server.NodeID {
				revision := n.Revision
				item.Revision = &revision
				item.Status = n.Status
				item.Message = tunnelPublishFailureMessage(n)
				if !finished {
					item.Status = "publishing"
					item.Message = "发布仍在进行"
				}
			}
		}
		if finished && item.Status != "applied" && item.Status != "unchanged" {
			if result.Status == "success" {
				result.Status = "failed"
			}
			if item.Status == "skipped" {
				item.Message = "发布中止，未下发"
			}
		}
		result.Servers = append(result.Servers, item)
	}
	if len(deployed.Nodes) == 0 {
		// No changed node was queued. Preserve the existing no-op result/history.
		if _, err := s.Repository.Database.ExecContext(work, "DELETE FROM deployment_batches WHERE id=? AND status='success' AND tunnel_finalized=1", batchID); err != nil {
			return result, err
		}
		result.BatchID = ""
	}
	if result.Status != "success" {
		return result, nil
	}
	for _, server := range servers {
		removable, e := deploy.GostRemovable(work, server.NodeID)
		if e != nil {
			return result, e
		}
		if removable {
			result.GostRemovable = append(result.GostRemovable, server)
		}
	}
	return result, nil
}

func (r *Repository) finishTunnelPublicationTx(ctx context.Context, tx *sql.Tx, p tunnelPublication) error {
	finish := func(table, kind, objectID, status string, version int64) error {
		if status == "pending_delete" {
			var current int64
			if e := tx.QueryRowContext(ctx, "SELECT draft_version FROM "+table+" WHERE id=?", objectID).Scan(&current); e != nil {
				return e
			}
			if current != version {
				return tunnelFail("stale", 409, "发布期间草稿已改变，请重新发布")
			}
			if _, e := tx.ExecContext(ctx, "DELETE FROM port_claims WHERE owner_kind=? AND owner_id=?", kind, objectID); e != nil {
				return e
			}
			_, e := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE id=? AND draft_version=?", objectID, version)
			return e
		}
		res, e := tx.ExecContext(ctx, "UPDATE "+table+" SET status=CASE WHEN draft_version=? THEN 'published' ELSE status END,published_version=?,published_at=? WHERE id=?", version, version, timestamp(), objectID)
		if e != nil {
			return e
		}
		count, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if count != 1 {
			return tunnelFail("stale", 409, "发布期间草稿已改变，请重新发布")
		}
		_, e = tx.ExecContext(ctx, `DELETE FROM port_claims WHERE owner_kind=? AND owner_id=? AND EXISTS(SELECT 1 FROM `+table+` WHERE id=? AND draft_version=?) AND NOT EXISTS(SELECT 1 FROM tunnel_objects o JOIN inbounds i ON i.id=o.object_id WHERE o.owner_id=? AND o.owner_kind=? AND i.node_id=port_claims.node_id AND i.port=port_claims.port)`, kind, objectID, objectID, version, objectID, strings.ReplaceAll(kind, "tunnel_hop", "tunnel"))
		return e
	}
	for _, rule := range p.rules {
		if err := finish("tunnel_rules", "rule", rule.ID, rule.Status, rule.DraftVersion); err != nil {
			return err
		}
		if rule.Status != "pending_delete" {
			if err := r.saveRelaySnapshot(ctx, tx, p.relays[rule.ID]); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, "DELETE FROM subscription_route_dependencies WHERE endpoint_ref=?", "relay:"+rule.ID); err != nil {
				return err
			}
		}
	}
	for _, t := range p.tunnels {
		if err := finish("tunnels", "tunnel_hop", t.ID, t.Status, t.DraftVersion); err != nil {
			return err
		}
	}
	return nil
}

// Only the revision result code is exposed; Agent diagnostic text stays private.
func tunnelPublishFailureMessage(n CanvasPublishNode) string {
	message := ""
	if n.AutomaticRollback {
		message = "配置应用失败，已自动回滚"
	} else if n.Status == "rolled_back" {
		return "后续服务器失败，已回滚"
	} else if n.Status == "rollback_failed" {
		return "自动回滚失败"
	} else if n.Status == "failed" {
		message = "服务器配置发布失败"
	}
	if message != "" && n.FailureCode != "" {
		message += "（" + n.FailureCode + "）"
	}
	return message
}

// publishDependsOn reports whether node is already ordered after dependency,
// directly or through other nodes, in a before map for canvasPublishOrder.
func publishDependsOn(before map[string][]string, node, dependency string) bool {
	seen := map[string]bool{}
	stack := []string{node}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == dependency {
			return true
		}
		if seen[current] {
			continue
		}
		seen[current] = true
		stack = append(stack, before[current]...)
	}
	return false
}
