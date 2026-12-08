package deployment

import (
	"context"
	"errors"
	"net/http"
	"proxycontrol/internal/panel/auth"
	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/platform/httpapi"
	"proxycontrol/pkg/contracts/desiredstate"
	"strconv"
	"strings"
)

type Handler struct {
	Repository *Repository
	Nodes      *node.Repository
	Auth       *auth.Handler
	Audit      auth.Audit
	Users      UserAccess
	Proxy      ProxyConfiguration
	Networks   proxy.NetworkResolver
}

func (h *Handler) Register(mux *http.ServeMux, reads *Handler) {
	mux.Handle("GET /api/v1/task-records", h.Auth.Require(http.HandlerFunc(reads.taskHistory), true))
	mux.Handle("GET /api/v1/nodes/inbound-states", h.Auth.Require(http.HandlerFunc(reads.inboundStatesBatch), false))
	mux.Handle("GET /api/v1/nodes/publish-preview", h.Auth.Require(http.HandlerFunc(reads.previewNodePublish), true))
	mux.Handle("GET /api/v1/policies/publications", h.Auth.Require(http.HandlerFunc(reads.policyPublications), true))
	mux.Handle("GET /api/v1/runtime-topology", h.Auth.Require(http.HandlerFunc(h.publishedTopology), true))
	mux.Handle("POST /api/v1/nodes/{id}/restart-core", h.Auth.Require(http.HandlerFunc(h.restartNode), true))
	mux.Handle("GET /api/v1/nodes/{id}/restart-core", h.Auth.Require(http.HandlerFunc(h.restartTasks), true))
	mux.Handle("GET /api/v1/nodes/{id}/inbound-states", h.Auth.Require(http.HandlerFunc(reads.inboundStates), false))
	mux.Handle("GET /api/v1/revisions", h.Auth.Require(http.HandlerFunc(reads.list), true))
	mux.Handle("GET /api/v1/revisions/{id}/diff", h.Auth.Require(http.HandlerFunc(h.diff), true))
	mux.Handle("POST /api/v1/revisions", h.Auth.Require(http.HandlerFunc(h.create), true))
	mux.Handle("POST /api/v1/revisions/user-access", h.Auth.Require(http.HandlerFunc(h.userAccess), true))
	mux.Handle("POST /api/v1/revisions/proxy", h.Auth.Require(http.HandlerFunc(h.proxyRevision), true))
	mux.Handle("POST /api/v1/revisions/{id}/deploy", h.Auth.Require(http.HandlerFunc(h.deploy), true))
	mux.Handle("GET /api/v1/deployment-batches", h.Auth.Require(http.HandlerFunc(h.batches), true))
	mux.Handle("GET /api/v1/deployment-batches/{id}", h.Auth.Require(http.HandlerFunc(h.batch), true))
	mux.Handle("POST /api/v1/deployment-batches", h.Auth.Require(http.HandlerFunc(h.createBatch), true))
	mux.Handle("POST /api/v1/deployment-batches/relay", h.Auth.Require(http.HandlerFunc(h.createRelayBatch), true))
	mux.Handle("POST /api/v1/deployment-batches/{id}/deploy", h.Auth.Require(http.HandlerFunc(h.deployBatch), true))
	mux.Handle("POST /api/v1/deployment-batches/{id}/rollback", h.Auth.Require(http.HandlerFunc(h.rollbackBatch), true))
	mux.Handle("POST /api/v1/nodes/{id}/rollback", h.Auth.Require(http.HandlerFunc(h.rollbackNode), true))
	mux.Handle("POST /api/v1/nodes/{id}/publish", h.Auth.Require(http.HandlerFunc(h.publishNode), true))
	mux.Handle("POST /api/v1/nodes/{id}/baseline", h.Auth.Require(http.HandlerFunc(h.publishBaseline), true))
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	page, size, err := httpapi.Pagination(r)
	if err != nil {
		httpapi.Error(w, 400, "invalid_request", "Invalid pagination")
		return
	}
	nodeID := strings.TrimSpace(r.URL.Query().Get("nodeId"))
	if nodeID != "" && len(nodeID) > 128 {
		httpapi.Error(w, 400, "invalid_request", "Invalid nodeId")
		return
	}
	var items []Revision
	var total int
	if nodeID != "" {
		items, total, err = h.Repository.ListForNode(r.Context(), nodeID, page, size)
	} else {
		items, total, err = h.Repository.List(r.Context(), page, size)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	httpapi.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "pageSize": size})
}
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Summary string             `json:"summary"`
		State   desiredstate.State `json:"state"`
	}
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(body.Summary) == "" || len(body.Summary) > 512 {
		httpapi.Error(w, 400, "invalid_request", "Revision summary required")
		return
	}
	body.State.Revision = 1
	if err := body.State.Validate(); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	// A user credential that exists only inside a revision cannot survive: the
	// proxy renderer and every automatic quota revision read user credentials
	// from the users and inbounds business data, so the next publication would
	// silently drop it. Raw revisions therefore carry internal credentials only.
	for _, credential := range body.State.Credentials {
		if !credential.Internal {
			httpapi.Error(w, 400, "unmanaged_user_credentials", "Raw revisions cannot carry user credentials; create devices under Users and publish the node's inbounds or the user access draft instead")
			return
		}
	}
	n, err := h.Nodes.Get(r.Context(), body.State.NodeID)
	if err != nil || !n.Enabled {
		httpapi.Error(w, 400, "invalid_request", "Target node missing or disabled")
		return
	}
	revision, err := h.Repository.Create(r.Context(), body.State, auth.Actor(r.Context()).Username, body.Summary)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, "创建配置版本", strconv.FormatInt(revision.ID, 10), "成功", r.RemoteAddr); err != nil {
		h.fail(w, err)
		return
	}
	httpapi.JSON(w, 201, revision)
}
func (h *Handler) deploy(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		httpapi.Error(w, 400, "invalid_request", "Invalid revision ID")
		return
	}
	if err := h.deployRevision(r.Context(), id); err != nil {
		h.fail(w, err)
		return
	}
	if err := h.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, "发布配置版本", strconv.FormatInt(id, 10), "成功", r.RemoteAddr); err != nil {
		h.fail(w, err)
		return
	}
	httpapi.JSON(w, 202, map[string]any{"revision": id, "status": "pending"})
}

// publishNode creates the node's draft from its business data and publishes it
// in one step. The pages that only ever created a draft now reach the node
// without a second call, while the draft they used to leave behind is still
// what gets published, so a refused deploy names it in the error and the Owner
// can retry it from the node's configuration history.
func (h *Handler) publishNode(w http.ResponseWriter, r *http.Request) {
	nodeID := r.PathValue("id")
	var body struct {
		Summary     string `json:"summary"`
		OnlyChanged bool   `json:"onlyChanged"`
	}
	if err := httpapi.Decode(w, r, &body); err != nil {
		httpapi.Error(w, 400, "invalid_request", err.Error())
		return
	}
	if strings.TrimSpace(body.Summary) == "" || len(body.Summary) > 512 {
		httpapi.Error(w, 400, "invalid_request", "Revision summary required")
		return
	}
	publication, err := h.publishOne(r.Context(), nodeID, body.Summary, auth.Actor(r.Context()).Username, r.RemoteAddr, body.OnlyChanged)
	if err != nil {
		h.fail(w, err)
		return
	}
	if publication.Unchanged {
		httpapi.JSON(w, http.StatusOK, map[string]string{"status": "unchanged"})
		return
	}
	if publication.BatchID != "" {
		httpapi.JSON(w, http.StatusAccepted, map[string]any{"revision": publication.Revision, "status": publication.Status, "batchId": publication.BatchID})
		return
	}
	httpapi.JSON(w, 202, map[string]any{"revision": publication.Revision, "status": "pending"})
}

// nodePublication is the outcome of publishing one node's business data.
// BatchID is set when the node's server egress targets joined a batch.
type nodePublication struct {
	Unchanged bool
	Revision  int64
	Status    string
	BatchID   string
}

// publishOne publishes one node exactly like POST /nodes/{id}/publish; the
// background node publish operation shares it. remote is the address recorded
// in the audit log.
func (h *Handler) publishOne(ctx context.Context, nodeID, summary, actor, remote string, onlyChanged bool) (nodePublication, error) {
	if onlyChanged {
		changed, err := h.nodePublicationChanged(ctx, nodeID)
		if err != nil {
			return nodePublication{}, &apiFailure{Status: 409, Code: "node_publish_preview_failed", Message: err.Error()}
		}
		if !changed {
			return nodePublication{Unchanged: true}, nil
		}
	}
	if planner, ok := h.Proxy.(interface {
		ServerEgressSnapshots(context.Context, string, proxy.AccessReader, func(context.Context, string) (desiredstate.State, []string, error)) ([]proxy.NodeSnapshot, error)
	}); ok && h.Users != nil {
		snapshots, err := planner.ServerEgressSnapshots(ctx, nodeID, h.Users, h.Repository.PublishedWithIntent)
		if err != nil {
			var capability *node.CapabilityError
			if errors.As(err, &capability) {
				return nodePublication{}, err
			}
			return nodePublication{}, &apiFailure{Status: 409, Code: "server_egress_preflight_failed", Message: err.Error()}
		}
		if len(snapshots) != 0 {
			return h.publishServerEgress(ctx, nodeID, summary, actor, remote, snapshots)
		}
	}
	revision, err := h.createProxyRevision(ctx, nodeID, summary, actor)
	if err != nil {
		return nodePublication{}, err
	}
	if err := h.deployRevision(ctx, revision.ID); err != nil {
		return nodePublication{}, withRevision(err, revision.ID)
	}
	if err := h.Audit.Record(ctx, actor, "发布节点配置", nodeID, "成功", remote); err != nil {
		return nodePublication{}, err
	}
	return nodePublication{Revision: revision.ID, Status: "pending"}, nil
}

func (h *Handler) publishServerEgress(ctx context.Context, entryID, summary, actor, remote string, snapshots []proxy.NodeSnapshot) (nodePublication, error) {
	publisher := CanvasPublisher{Repository: h.Repository}
	result, err := publisher.PublishCanvas(ctx, summary, actor, snapshots)
	if err != nil {
		var capability *node.CapabilityError
		if errors.As(err, &capability) {
			return nodePublication{}, err
		}
		return nodePublication{}, &apiFailure{Status: 409, Code: "server_egress_unavailable", Message: err.Error()}
	}
	for _, item := range result.Nodes {
		if item.NodeID != entryID {
			continue
		}
		if err := h.Audit.Record(ctx, actor, "发布节点策略服务器出站", entryID, "成功", remote); err != nil {
			return nodePublication{}, err
		}
		return nodePublication{Revision: item.Revision, Status: item.Status, BatchID: result.BatchID}, nil
	}
	return nodePublication{}, errors.New("server egress publication has no entry revision")
}

// deployRevision hands a stored revision to the node's Agent. The revision
// endpoint and the one-step publication share it, so both answer a refused
// dependency or a busy node identically.
func (h *Handler) deployRevision(ctx context.Context, id int64) error {
	state, err := h.Repository.State(ctx, id)
	if err != nil {
		return &apiFailure{Status: 404, Code: "not_found", Message: "Revision not found"}
	}
	if err := h.checkRelayTargets(ctx, state); err != nil {
		return &apiFailure{Status: 409, Code: "dependency_not_ready", Message: err.Error()}
	}
	if err := h.Repository.Deploy(ctx, id); err != nil {
		if errors.Is(err, node.ErrNoUserCore) {
			return err
		}
		var capability *node.CapabilityError
		if errors.As(err, &capability) {
			return &apiFailure{Status: 409, Code: capability.Code(), Message: capability.Message}
		}
		return &apiFailure{Status: 409, Code: "deployment_conflict", Message: err.Error()}
	}
	return nil
}

// apiFailure is a failure a shared helper reports with the status and error code
// of the endpoint that used to own the logic. Details travel inside the error
// body, the same way a refused node deletion reports its blockers.
type apiFailure struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (f *apiFailure) Error() string { return f.Message }

// withRevision names the draft a refused one-step publication left behind, so
// the caller can offer to retry it instead of saving the configuration again.
func withRevision(err error, revision int64) error {
	var failure *apiFailure
	if !errors.As(err, &failure) {
		return err
	}
	details := map[string]any{"revision": revision}
	for key, value := range failure.Details {
		details[key] = value
	}
	return &apiFailure{Status: failure.Status, Code: failure.Code, Message: failure.Message, Details: details}
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, node.ErrNoUserCore) {
		httpapi.Error(w, 400, "no_user_core", err.Error())
		return
	}
	var capability *node.CapabilityError
	if errors.As(err, &capability) {
		httpapi.Error(w, 409, capability.Code(), capability.Message)
		return
	}
	var failure *apiFailure
	if errors.As(err, &failure) {
		if len(failure.Details) == 0 {
			httpapi.Error(w, failure.Status, failure.Code, failure.Message)
		} else {
			httpapi.ErrorDetails(w, failure.Status, failure.Code, failure.Message, failure.Details)
		}
		return
	}
	if errors.Is(err, ErrDependency) {
		httpapi.Error(w, 409, "dependency_not_ready", err.Error())
		return
	}
	h.Auth.Logger.Error("deployment failed", "error", err)
	httpapi.Error(w, 500, "internal_error", "Deployment operation failed")
}
