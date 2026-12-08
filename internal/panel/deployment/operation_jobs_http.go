package deployment

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"proxycontrol/internal/panel/auth"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/platform/httpapi"
	"proxycontrol/pkg/contracts/desiredstate"
)

// OperationHandler creates background operations and reports their progress.
type OperationHandler struct {
	Deployments *Handler
	Runner      *OperationRunner
	Tunnels     TunnelOperations
}

func (h *OperationHandler) Register(mux *http.ServeMux) {
	require := h.Deployments.Auth.Require
	mux.Handle("POST /api/v1/operation-jobs/node-publish", require(http.HandlerFunc(h.nodePublish), true))
	mux.Handle("POST /api/v1/operation-jobs/baseline-upgrade", require(http.HandlerFunc(h.baselineUpgrade), true))
	mux.Handle("POST /api/v1/operation-jobs/core-install", require(http.HandlerFunc(h.coreInstall), true))
	mux.Handle("POST /api/v1/tunnels/apply", require(http.HandlerFunc(h.tunnelApply), true))
	mux.Handle("GET /api/v1/operation-jobs/current", require(http.HandlerFunc(h.current), true))
	mux.Handle("GET /api/v1/operation-jobs/{id}", require(http.HandlerFunc(h.get), true))
	mux.Handle("POST /api/v1/operation-jobs/{id}/resume", require(http.HandlerFunc(h.resume), true))
	mux.Handle("POST /api/v1/operation-jobs/{id}/cancel", require(http.HandlerFunc(h.cancel), true))
}

var operationKindLabels = map[string]string{
	OperationNodePublish:     "发布节点策略",
	OperationTunnelApply:     "应用隧道与规则",
	OperationBaselineUpgrade: "发布基础配置后升级",
	OperationCoreInstall:     "安装 Nginx 守卫",
}

func (h *OperationHandler) nodePublish(w http.ResponseWriter, r *http.Request) {
	var body nodePublishInput
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(body.Summary) == "" || len(body.Summary) > 512 {
		httpapi.Error(w, 400, "invalid_request", "Revision summary required")
		return
	}
	ids := uniqueIDs(body.NodeIDs)
	if len(ids) == 0 {
		httpapi.Error(w, 400, "invalid_request", "请至少选择一个节点")
		return
	}
	steps := []OperationStep{}
	for _, nodeID := range ids {
		name, ok := h.nodeName(w, r, nodeID)
		if !ok {
			return
		}
		steps = append(steps, OperationStep{NodeID: nodeID, NodeName: name, Action: stepPublishChanged})
	}
	body.NodeIDs = ids
	h.create(w, r, OperationNodePublish, body, steps, nil)
}

type baselineUpgradeItem struct {
	NodeID    string `json:"nodeId"`
	Action    string `json:"action"`
	Component string `json:"component"`
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
}

type baselineUpgradeInput struct {
	Items []baselineUpgradeItem `json:"items"`
}

func (h *OperationHandler) baselineUpgrade(w http.ResponseWriter, r *http.Request) {
	var body baselineUpgradeInput
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	if len(body.Items) == 0 {
		httpapi.Error(w, 400, "invalid_request", "请至少选择一台服务器")
		return
	}
	seen := map[string]bool{}
	steps := []OperationStep{}
	for _, item := range body.Items {
		if item.NodeID == "" || seen[item.NodeID] || strings.TrimSpace(item.Version) == "" {
			httpapi.Error(w, 400, "invalid_request", "每台服务器只能出现一次，并须指定版本")
			return
		}
		seen[item.NodeID] = true
		var followUp OperationStep
		var err error
		switch item.Action {
		case stepAgentUpdate:
			followUp = OperationStep{Action: stepAgentUpdate}
			followUp.input, err = marshalStepInput(agentUpdateStepInput{Version: item.Version})
		case stepCoreInstall:
			if item.Component == "" || item.URL == "" || item.SHA256 == "" {
				httpapi.Error(w, 400, "invalid_request", "内核安装须指定组件、版本、资产地址和摘要")
				return
			}
			followUp = OperationStep{Action: stepCoreInstall}
			followUp.input, err = marshalStepInput(coreInstallStepInput{Component: item.Component, Version: item.Version, URL: item.URL, SHA256: item.SHA256})
		default:
			httpapi.Error(w, 400, "invalid_request", "未知的升级动作")
			return
		}
		if err != nil {
			h.Deployments.fail(w, err)
			return
		}
		nodeSteps, ok := h.nodeSteps(w, r, item.NodeID, followUp)
		if !ok {
			return
		}
		steps = append(steps, nodeSteps...)
	}
	h.create(w, r, OperationBaselineUpgrade, body, steps, nil)
}

type coreInstallInput struct {
	NodeID    string `json:"nodeId"`
	Component string `json:"component"`
}

func (h *OperationHandler) coreInstall(w http.ResponseWriter, r *http.Request) {
	var body coreInstallInput
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	if body.NodeID == "" || body.Component != desiredstate.CoreNginx {
		httpapi.Error(w, 400, "invalid_request", "只支持为一台服务器安装 Nginx 守卫")
		return
	}
	install := OperationStep{Action: stepCoreInstall}
	var err error
	if install.input, err = marshalStepInput(coreInstallStepInput{Component: body.Component, Wait: true}); err != nil {
		h.Deployments.fail(w, err)
		return
	}
	steps, ok := h.nodeSteps(w, r, body.NodeID, install)
	if !ok {
		return
	}
	h.create(w, r, OperationCoreInstall, body, steps, nil)
}

// tunnelApply checks the selection at once; a refused plan creates no job and
// is answered with the plan, so the page shows the same problem it did before.
func (h *OperationHandler) tunnelApply(w http.ResponseWriter, r *http.Request) {
	var selection proxy.PublishSelection
	if err := httpapi.Decode(w, r, &selection); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	plan, err := h.Tunnels.PlanTunnels(r.Context(), selection)
	if err != nil {
		h.failTunnel(w, err)
		return
	}
	if !plan.OK || len(plan.Conflicts) > 0 {
		httpapi.JSON(w, http.StatusOK, map[string]any{"plan": plan, "job": nil})
		return
	}
	steps, err := h.Deployments.tunnelSteps(r.Context(), plan, false)
	if err != nil {
		h.Deployments.fail(w, err)
		return
	}
	h.create(w, r, OperationTunnelApply, tunnelApplyInput{Selection: selection}, steps, map[string]any{"plan": plan})
}

func (h *OperationHandler) failTunnel(w http.ResponseWriter, err error) {
	if status, code, message, details, ok := proxy.TunnelFailure(err); ok {
		httpapi.ErrorDetails(w, status, code, message, details)
		return
	}
	if errors.Is(err, proxy.ErrNotFound) {
		httpapi.Error(w, 404, "not_found", "对象不存在")
		return
	}
	if errors.Is(err, proxy.ErrRelayDependency) {
		httpapi.Error(w, 409, "dependency_not_ready", err.Error())
		return
	}
	h.Deployments.fail(w, err)
}

// tunnelSteps installs GOST on the servers the plan names (after a baseline
// where the server never confirmed a configuration) and then publishes.
func (h *Handler) tunnelSteps(ctx context.Context, plan proxy.PublishPlan, retried bool) ([]OperationStep, error) {
	steps := []OperationStep{}
	for _, server := range plan.InstallGost {
		install := OperationStep{Action: stepCoreInstall}
		var err error
		if install.input, err = marshalStepInput(coreInstallStepInput{Component: desiredstate.CoreGost, Wait: true}); err != nil {
			return nil, err
		}
		current, err := h.Repository.Current(ctx, server.NodeID)
		if err != nil {
			return nil, err
		}
		if current == 0 {
			steps = append(steps, OperationStep{NodeID: server.NodeID, NodeName: server.Name, Action: stepBaseline})
		}
		install.NodeID, install.NodeName = server.NodeID, server.Name
		steps = append(steps, install)
	}
	publish := OperationStep{Action: stepTunnelPublish, NodeName: "隧道与规则"}
	var err error
	publish.input, err = marshalStepInput(tunnelPublishStepInput{Start: proxy.TunnelStart{Servers: tunnelPlanServers(plan)}, Retried: retried})
	if err != nil {
		return nil, err
	}
	return append(steps, publish), nil
}

func tunnelPlanServers(plan proxy.PublishPlan) []proxy.GostInstallNode {
	servers := []proxy.GostInstallNode{}
	for _, server := range plan.Servers {
		servers = append(servers, proxy.GostInstallNode{NodeID: server.NodeID, Name: server.NodeName})
	}
	return servers
}

// nodeSteps answers a node's baseline (when it never confirmed a
// configuration) followed by the given step.
func (h *OperationHandler) nodeSteps(w http.ResponseWriter, r *http.Request, nodeID string, followUp OperationStep) ([]OperationStep, bool) {
	name, ok := h.nodeName(w, r, nodeID)
	if !ok {
		return nil, false
	}
	current, err := h.Deployments.Repository.Current(r.Context(), nodeID)
	if err != nil {
		h.Deployments.fail(w, err)
		return nil, false
	}
	steps := []OperationStep{}
	if current == 0 {
		steps = append(steps, OperationStep{NodeID: nodeID, NodeName: name, Action: stepBaseline})
	}
	followUp.NodeID, followUp.NodeName = nodeID, name
	return append(steps, followUp), true
}

func (h *OperationHandler) nodeName(w http.ResponseWriter, r *http.Request, nodeID string) (string, bool) {
	n, err := h.Deployments.Nodes.Get(r.Context(), nodeID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && n.DeletedAt != "" {
		httpapi.Error(w, 404, "not_found", "服务器不存在："+nodeID)
		return "", false
	}
	if err != nil {
		h.Deployments.fail(w, err)
		return "", false
	}
	return n.Name, true
}

func (h *OperationHandler) create(w http.ResponseWriter, r *http.Request, kind string, input any, steps []OperationStep, extra map[string]any) {
	actor := auth.Actor(r.Context()).Username
	job, err := h.Deployments.Repository.CreateOperationJob(r.Context(), kind, actor, r.RemoteAddr, input, steps)
	var active *OperationActiveError
	if errors.As(err, &active) {
		httpapi.ErrorDetails(w, 409, "operation_job_active", active.Error(), map[string]any{"jobId": active.JobID})
		return
	}
	if err != nil {
		h.Deployments.fail(w, err)
		return
	}
	if err := h.Deployments.Audit.Record(r.Context(), actor, "创建后台操作："+operationKindLabels[kind], job.ID, "成功", r.RemoteAddr); err != nil {
		h.Deployments.fail(w, err)
		return
	}
	h.Runner.Wake()
	if extra == nil {
		httpapi.JSON(w, http.StatusAccepted, job)
		return
	}
	extra["job"] = job
	httpapi.JSON(w, http.StatusAccepted, extra)
}

func (h *OperationHandler) current(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	kind := r.URL.Query().Get("kind")
	if _, ok := operationKindLabels[kind]; !ok {
		httpapi.Error(w, 400, "invalid_request", "Unknown operation kind")
		return
	}
	job, ok, err := h.Deployments.Repository.CurrentOperationJob(r.Context(), kind)
	if err != nil {
		h.Deployments.fail(w, err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httpapi.JSON(w, http.StatusOK, job)
}

func (h *OperationHandler) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	job, err := h.Deployments.Repository.OperationJob(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		httpapi.Error(w, 404, "not_found", "Operation not found")
		return
	}
	if err != nil {
		h.Deployments.fail(w, err)
		return
	}
	httpapi.JSON(w, http.StatusOK, job)
}

func (h *OperationHandler) resume(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SkipCurrent bool `json:"skipCurrent"`
	}
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	action := "继续后台操作"
	if body.SkipCurrent {
		action = "跳过当前节点并继续后台操作"
	}
	h.transition(w, r, action, func(ctx context.Context, jobID string) error {
		return h.Deployments.Repository.ResumeOperationJob(ctx, jobID, body.SkipCurrent)
	})
}

func (h *OperationHandler) cancel(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, "停止后台操作", h.Deployments.Repository.CancelOperationJob)
}

func (h *OperationHandler) transition(w http.ResponseWriter, r *http.Request, action string, apply func(context.Context, string) error) {
	jobID := r.PathValue("id")
	err := apply(r.Context(), jobID)
	if errors.Is(err, ErrOperationState) {
		httpapi.Error(w, 409, "operation_state", "后台操作当前状态不允许此操作")
		return
	}
	if err != nil {
		h.Deployments.fail(w, err)
		return
	}
	if err := h.Deployments.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, action, jobID, "成功", r.RemoteAddr); err != nil {
		h.Deployments.fail(w, err)
		return
	}
	h.Runner.Wake()
	job, err := h.Deployments.Repository.OperationJob(r.Context(), jobID)
	if err != nil {
		h.Deployments.fail(w, err)
		return
	}
	httpapi.JSON(w, http.StatusOK, job)
}

func uniqueIDs(ids []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range ids {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
