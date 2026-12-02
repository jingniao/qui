package proxy

import (
	"errors"
	"net/http"
	"proxycontrol/internal/panel/auth"
	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/platform/httpapi"
	"proxycontrol/pkg/contracts/desiredstate"
)

type Handler struct {
	Service *Service
	Auth    *auth.Handler
	Audit   auth.Audit
	// Users reads the user credentials a node snapshot needs. Publishing a
	// canvas scheme snapshots the nodes it touches, exactly like a publish from
	// the node page.
	Users        AccessReader
	RelayProxies RelayProxies
	// OnEgressServiceSets notifies the policy source refresher when a saved
	// inbound egress list starts naming rule sets.
	OnEgressServiceSets func(ids ...string)
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/inbounds/{id}/reachability", h.Auth.Require(http.HandlerFunc(h.reachability), true))
	for pattern, handler := range map[string]http.HandlerFunc{"GET /api/v1/inbounds": h.listInbounds, "GET /api/v1/inbounds/{id}/deletion-preview": h.previewInboundDeletion, "POST /api/v1/inbounds": h.saveInbound, "PUT /api/v1/inbounds/{id}": h.saveInbound, "DELETE /api/v1/inbounds/{id}": h.deleteInbound, "GET /api/v1/outbounds": h.listOutbounds, "POST /api/v1/outbounds": h.saveOutbound, "PUT /api/v1/outbounds/{id}": h.saveOutbound, "DELETE /api/v1/outbounds/{id}": h.deleteOutbound} {
		mux.Handle(pattern, h.Auth.Require(handler, true))
	}
	// The protocol capability basis is read-only and non-sensitive, so both Owner
	// and Viewer may read it. It is the same table the server validates against.
	mux.Handle("GET /api/v1/protocol-support", h.Auth.Require(http.HandlerFunc(h.protocolSupport), false))
	h.registerCanvas(mux)
	h.registerTunnels(mux)
}

func (h *Handler) reachability(w http.ResponseWriter, r *http.Request) {
	i, err := h.Service.Repository.Inbound(r.Context(), r.PathValue("id"), false)
	if err != nil {
		h.fail(w, err)
		return
	}
	udpOnly := i.Protocol == "hysteria2" || i.Protocol == "tuic" || i.Protocol == "wireguard" ||
		(i.Protocol == "forward" && i.Settings.Forward != nil && i.Settings.Forward.Network == "udp")
	if udpOnly {
		httpapi.JSON(w, 200, map[string]any{"supported": false, "reachable": nil, "code": "udp_probe_unsupported", "origin": "panel", "transport": "udp"})
		return
	}
	n, err := h.Service.Nodes.Get(r.Context(), i.NodeID)
	if err != nil {
		h.fail(w, err)
		return
	}
	transport := "tcp"
	if i.Settings.Security == "tls" {
		transport = "tls"
	}
	err = node.PanelReachability(r.Context(), n.PublicIP, i.Port, i.Settings.ServerName, transport == "tls", i.Settings.TrustedCAPEM, i.Settings.CertificatePEM)
	code := "reachable"
	if err != nil {
		code = "unreachable"
	}
	httpapi.JSON(w, 200, map[string]any{"supported": true, "reachable": err == nil, "code": code, "origin": "panel", "transport": transport})
}
func (h *Handler) protocolSupport(w http.ResponseWriter, r *http.Request) {
	httpapi.JSON(w, 200, map[string]any{"protocols": desiredstate.ProtocolSupportTable()})
}
func (h *Handler) listInbounds(w http.ResponseWriter, r *http.Request) {
	page, size, err := httpapi.Pagination(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	items, total, err := h.Service.Repository.Inbounds(r.Context(), r.URL.Query().Get("nodeId"), page, size, false)
	if err != nil {
		h.internal(w, err)
		return
	}
	if err := h.Service.Repository.ProjectInboundRoutes(r.Context(), items); err != nil {
		h.internal(w, err)
		return
	}
	httpapi.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "pageSize": size})
}
func (h *Handler) listOutbounds(w http.ResponseWriter, r *http.Request) {
	page, size, err := httpapi.Pagination(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	items, total, err := h.Service.Repository.Outbounds(r.Context(), r.URL.Query().Get("nodeId"), page, size, false)
	if err != nil {
		h.internal(w, err)
		return
	}
	httpapi.JSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "pageSize": size})
}
func (h *Handler) saveInbound(w http.ResponseWriter, r *http.Request) {
	var input InboundInput
	if err := httpapi.Decode(w, r, &input); err != nil {
		h.fail(w, err)
		return
	}
	inbound, err := h.Service.SaveInbound(r.Context(), r.PathValue("id"), input)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, "保存入站配置", inbound.Name, "成功", r.RemoteAddr); err != nil {
		h.internal(w, err)
		return
	}
	if h.OnEgressServiceSets != nil && inbound.EgressSourceMode != desiredstate.EgressModeAll && len(inbound.EgressSourceList.ServiceIDs) > 0 {
		h.OnEgressServiceSets(inbound.EgressSourceList.ServiceIDs...)
	}
	status := 200
	if r.Method == http.MethodPost {
		status = 201
	}
	httpapi.JSON(w, status, inbound)
}
func (h *Handler) saveOutbound(w http.ResponseWriter, r *http.Request) {
	if err := h.Service.Repository.refuseManagedImportOutbound(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	var input OutboundInput
	if err := httpapi.Decode(w, r, &input); err != nil {
		h.fail(w, err)
		return
	}
	outbound, err := h.Service.SaveOutbound(r.Context(), r.PathValue("id"), input)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, "保存出站配置", outbound.Name, "成功", r.RemoteAddr); err != nil {
		h.internal(w, err)
		return
	}
	status := 200
	if r.Method == http.MethodPost {
		status = 201
	}
	httpapi.JSON(w, status, outbound)
}
func (h *Handler) deleteInbound(w http.ResponseWriter, r *http.Request) {
	result, err := h.Service.DeleteInbound(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failTunnel(w, err)
		return
	}
	if err := h.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, "删除入站配置", r.PathValue("id"), "成功", r.RemoteAddr); err != nil {
		h.internal(w, err)
		return
	}
	httpapi.JSON(w, 200, result)
}
func (h *Handler) previewInboundDeletion(w http.ResponseWriter, r *http.Request) {
	preview, err := h.Service.PreviewInboundDeletion(r.Context(), r.PathValue("id"))
	if err != nil {
		h.failTunnel(w, err)
		return
	}
	httpapi.JSON(w, 200, preview)
}
func (h *Handler) deleteOutbound(w http.ResponseWriter, r *http.Request) {
	if err := h.Service.Repository.refuseManagedImportOutbound(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	if err := h.Service.DeleteOutbound(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	if err := h.Audit.Record(r.Context(), auth.Actor(r.Context()).Username, "删除出站配置", r.PathValue("id"), "成功", r.RemoteAddr); err != nil {
		h.internal(w, err)
		return
	}
	w.WriteHeader(204)
}
func (h *Handler) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, node.ErrNoUserCore) {
		httpapi.Error(w, 400, "no_user_core", err.Error())
		return
	}
	var managed *tunnelError
	if errors.As(err, &managed) {
		h.failTunnel(w, err)
		return
	}
	if errors.Is(err, ErrNotFound) {
		httpapi.Error(w, 404, "not_found", err.Error())
		return
	}
	var capability *node.CapabilityError
	if errors.As(err, &capability) {
		status := 409
		if errors.Is(err, node.ErrInboundEgressUnsupported) || errors.Is(err, node.ErrInboundEgressUnsupportedCore) || errors.Is(err, node.ErrInboundEgressListUnsupported) || errors.Is(err, node.ErrInboundEgressListUnsupportedCore) {
			status = 400
		}
		httpapi.Error(w, status, capability.Code(), capability.Message)
		return
	}
	httpapi.Error(w, 400, "invalid_request", err.Error())
}
func (h *Handler) internal(w http.ResponseWriter, err error) {
	h.Auth.Logger.Error("proxy operation failed", "error", err)
	httpapi.Error(w, 500, "internal_error", "Proxy operation failed")
}
