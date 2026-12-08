package deployment

import (
	"context"
	"net/http"

	"proxycontrol/internal/panel/auth"
	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/platform/httpapi"
	"proxycontrol/pkg/contracts/desiredstate"
)

// baselineSummary marks the revision publishBaseline creates.
const baselineSummary = "auto: baseline before upgrade"

// publishBaseline gives an online node that never ran a configuration its first
// confirmed revision (v1.5.5 item 11). Agent and core updates are bound to the
// node's confirmed revision, which must be at least 1, so such a node could not
// be upgraded from the web. The baseline holds no inbound, user, outbound
// resource, policy or relay and never reads the node's drafts: the cores stay
// stopped and no user is affected. It is deployed like any revision, so the
// Agent validates it and rolls back on failure; the page queues the upgrade
// once the node confirms it.
func (h *Handler) publishBaseline(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	var body struct {
		ConfirmNodeID string `json:"confirmNodeId"`
	}
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	if body.ConfirmNodeID != nodeID {
		httpapi.Error(w, 400, "invalid_request", "confirmNodeId must match the node")
		return
	}
	revision, err := h.baselineOne(r.Context(), nodeID, auth.Actor(r.Context()).Username, r.RemoteAddr)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpapi.JSON(w, 202, map[string]any{"revision": revision, "status": "pending"})
}

// baselineOne publishes one node's baseline exactly like POST
// /nodes/{id}/baseline; background operations share it.
func (h *Handler) baselineOne(ctx context.Context, nodeID, actor, remote string) (int64, error) {
	n, err := h.Nodes.Get(ctx, nodeID)
	if err != nil || !n.Enabled || n.DeletedAt != "" {
		return 0, &apiFailure{Status: 404, Code: "not_found", Message: "Node not found or disabled"}
	}
	if n.Status != "online" && n.Status != "degraded" {
		return 0, &apiFailure{Status: 409, Code: "node_offline", Message: "节点离线或心跳已过期，无法发布基础配置。"}
	}
	current, err := h.Repository.Current(ctx, nodeID)
	if err != nil {
		return 0, err
	}
	if current > 0 {
		return 0, &apiFailure{Status: 409, Code: "baseline_not_needed", Message: "节点已有已确认的配置版本，可以直接升级。"}
	}
	network, err := proxy.ResolveNodeNetwork(ctx, h.Networks, n)
	if err != nil {
		return 0, &apiFailure{Status: 400, Code: "invalid_request", Message: err.Error()}
	}
	state := desiredstate.Baseline(nodeID, network)
	if err := state.Validate(); err != nil {
		return 0, err
	}
	if err := node.RequireOutboundSourceSupport(state, n.Capabilities, n.Name); err != nil {
		return 0, proxy.DescribeGateError(ctx, h.Networks, nodeID, err)
	}
	revision, err := h.Repository.CreateWithInboundIntent(ctx, state, []string{}, actor, baselineSummary)
	if err != nil {
		return 0, err
	}
	if err := h.deployRevision(ctx, revision.ID); err != nil {
		return 0, withRevision(err, revision.ID)
	}
	if err := h.Audit.Record(ctx, actor, "升级前发布基础配置", nodeID, "成功", remote); err != nil {
		return 0, err
	}
	return revision.ID, nil
}
