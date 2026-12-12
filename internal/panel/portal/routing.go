package portal

import (
	"errors"
	"net/http"
	"proxycontrol/internal/panel/subscription/rules"
	"proxycontrol/internal/platform/httpapi"
	"reflect"
	"time"
)

func (h *Handler) routing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	id := current(r).CurrentUser.ID
	// Templates are identical for all profiles. A card view needs no editor defaults.
	if r.Method == http.MethodGet && r.URL.Query().Get("view") == "defaults" {
		httpapi.JSON(w, 200, map[string]any{"recommendedDns": rules.RecommendedDNS(), "presets": rules.Presets()})
		return
	}
	svc := h.Service.Subscriptions
	candidates, err := svc.PersonalCandidates(ctx, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	endpoints := map[string]bool{}
	nodes := []map[string]string{}
	for _, c := range candidates.Items {
		key := rules.MemberEndpoint + c.Ref
		endpoints[key] = true
		nodes = append(nodes, map[string]string{"id": key, "name": c.Name + " · " + c.Protocol})
	}
	rows, err := h.Repository.Database.QueryContext(ctx, "SELECT id,name FROM service_sets WHERE purpose='routing' AND enabled=1 ORDER BY name,id")
	if err != nil {
		h.fail(w, err)
		return
	}
	defer rows.Close()
	services := map[string]bool{}
	items := []map[string]string{}
	for rows.Next() {
		var key, name string
		if err := rows.Scan(&key, &name); err != nil {
			h.fail(w, err)
			return
		}
		services[key] = true
		items = append(items, map[string]string{"id": rules.ServicePrefix + key, "name": name})
	}
	if err := rows.Err(); err != nil {
		h.fail(w, err)
		return
	}
	if r.Method == http.MethodGet {
		lib, err := svc.Repository.Personal(ctx, id)
		if err != nil {
			h.fail(w, err)
			return
		}
		result := map[string]any{"library": lib, "nodes": nodes, "candidates": candidates, "services": items}
		if r.URL.Query().Get("view") != "cards" {
			result["recommendedDns"] = rules.RecommendedDNS()
			result["presets"] = rules.Presets()
		}
		httpapi.JSON(w, 200, result)
		return
	}
	var lib rules.PersonalLibrary
	if err := httpapi.Decode(w, r, &lib); err != nil {
		httpapi.Error(w, 400, "routing_invalid", err.Error())
		return
	}
	if err := lib.Validate(ctx, services, endpoints); err != nil {
		httpapi.Error(w, 400, "routing_invalid", err.Error())
		return
	}
	if r.Method == http.MethodPost {
		if len(lib.Profiles) != 1 {
			httpapi.Error(w, 400, "routing_invalid", "请选择一套草稿")
			return
		}
		t, err := lib.Resolve(lib.Profiles[0].ID)
		if err != nil {
			httpapi.Error(w, 400, "routing_invalid", err.Error())
			return
		}
		result, err := svc.PersonalPreview(ctx, id, r.URL.Query().Get("format"), t)
		if err != nil {
			httpapi.Error(w, 400, "routing_invalid", "无法生成预览，请检查节点授权及订阅格式")
			return
		}
		httpapi.JSON(w, 200, result)
		return
	}
	previous, err := svc.Repository.Personal(ctx, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i := range lib.Profiles {
		profile := &lib.Profiles[i]
		profile.CreatedAt = now
		profile.UpdatedAt = now
		for _, old := range previous.Profiles {
			if old.ID != profile.ID {
				continue
			}
			if old.CreatedAt != "" {
				profile.CreatedAt = old.CreatedAt
			}
			if old.UpdatedAt != "" && old.Name == profile.Name && old.Description == profile.Description && reflect.DeepEqual(old.Endpoints, profile.Endpoints) && reflect.DeepEqual(old.Template, profile.Template) && reflect.DeepEqual(old.UIMetadata, profile.UIMetadata) {
				profile.UpdatedAt = old.UpdatedAt
			}
			break
		}
	}
	err = svc.Repository.SavePersonal(ctx, id, lib)
	if errors.Is(err, rules.ErrConflict) {
		httpapi.Error(w, 409, "routing_invalid", "配置已在其他页面更新，请刷新后重试")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	lib.Revision++
	httpapi.JSON(w, 200, lib)
}
