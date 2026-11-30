package deployment

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"proxycontrol/internal/panel/proxy"
	"proxycontrol/internal/platform/httpapi"
	"proxycontrol/pkg/contracts/desiredstate"
)

type policyPublicationDraftReader interface {
	PolicyPublicationDraft(context.Context, string, map[string]bool) (desiredstate.State, error)
}

type policyPublication struct {
	PolicyID  string                     `json:"policyId"`
	Status    string                     `json:"status"`
	Confirmed int                        `json:"confirmed"`
	Total     int                        `json:"total"`
	Failures  []policyPublicationFailure `json:"failures,omitempty"`
	enabled   bool
	applying  bool
}

type policyPublicationFailure struct {
	NodeName string `json:"nodeName"`
	Revision int64  `json:"revision"`
	Code     string `json:"code"`
	Rollback bool   `json:"rollback,omitempty"`
}

func (h *Handler) policyPublications(w http.ResponseWriter, r *http.Request) {
	const maxIDs = 100
	ids := strings.Split(r.URL.Query().Get("policyIds"), ",")
	if len(ids) > maxIDs {
		httpapi.Error(w, 400, "invalid_request", "Too many policy IDs")
		return
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 128 || wanted[id] {
			httpapi.Error(w, 400, "invalid_request", "Invalid or duplicate policy ID")
			return
		}
		wanted[id] = true
	}
	reader, ok := h.Proxy.(policyPublicationDraftReader)
	if !ok {
		httpapi.Error(w, 503, "unavailable", "Policy publication status unavailable")
		return
	}
	items, err := h.Repository.policyPublicationProgress(r.Context(), reader, ids, wanted)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"items": items})
}

type policyNodeRevisions struct {
	nodeID, name string
	running      int64
	pending      sql.NullInt64
}

func (r *Repository) policyNodeRevisions(ctx context.Context) ([]policyNodeRevisions, error) {
	// Waiting items already belong to an active batch, even when the entry
	// must wait for an exit server before its command can be dispatched.
	rows, err := r.Database.QueryContext(ctx, `WITH pending AS (
		SELECT node_id,revision FROM deployment_targets WHERE status='pending'
		UNION SELECT i.node_id,i.revision FROM deployment_batch_items i
		JOIN deployment_batches b ON b.id=i.batch_id
		WHERE b.status='deploying' AND i.status='waiting'
		UNION SELECT node_id,revision FROM deployment_commands WHERE status='pending'
	)
	SELECT n.id,n.name,coalesce(a.revision,0),max(p.revision)
	FROM nodes n LEFT JOIN node_runtime_state a ON a.node_id=n.id
	LEFT JOIN pending p ON p.node_id=n.id
	WHERE n.enabled=1 AND n.deleted_at IS NULL
	GROUP BY n.id,n.name,a.revision ORDER BY n.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []policyNodeRevisions
	for rows.Next() {
		var revisions policyNodeRevisions
		if err := rows.Scan(&revisions.nodeID, &revisions.name, &revisions.running, &revisions.pending); err != nil {
			return nil, err
		}
		nodes = append(nodes, revisions)
	}
	return nodes, rows.Err()
}

func (r *Repository) policyPublicationProgress(ctx context.Context, reader policyPublicationDraftReader, ids []string, wanted map[string]bool) ([]policyPublication, error) {
	items, err := r.policyPublicationItems(ctx, ids)
	if err != nil || len(items) == 0 {
		return items, err
	}
	nodes, err := r.policyNodeRevisions(ctx)
	if err != nil {
		return nil, err
	}
	for _, revisions := range nodes {
		draft, err := reader.PolicyPublicationDraft(ctx, revisions.nodeID, wanted)
		if err != nil {
			return nil, fmt.Errorf("读取服务器 %s 的策略草稿：%w", revisions.name, err)
		}
		read := func(revision int64) (map[string]publishedPolicyRule, error) {
			if revision == 0 {
				return nil, nil
			}
			state, err := r.State(ctx, revision)
			if err != nil {
				return nil, fmt.Errorf("读取服务器 %s 的配置 #%d：%w", revisions.name, revision, err)
			}
			return publicationRules(state, wanted), nil
		}
		running, err := read(revisions.running)
		if err != nil {
			return nil, err
		}
		pending, err := read(revisions.pending.Int64)
		if err != nil {
			return nil, err
		}
		next := publicationRules(draft, wanted)
		var unresolved []int
		for i := range items {
			item := &items[i]
			id := item.PolicyID
			if item.addNode(next[id], running[id], pending[id], revisions.pending.Valid) {
				unresolved = append(unresolved, i)
			}
		}
		if len(unresolved) == 0 {
			continue
		}
		failedRevision, failures, err := r.latestPolicyFailure(ctx, revisions)
		if err != nil {
			return nil, err
		}
		if len(failures) == 0 {
			continue
		}
		attempt, err := read(failedRevision)
		if err != nil {
			return nil, err
		}
		for _, i := range unresolved {
			item := &items[i]
			if samePublishedPolicy(next[item.PolicyID], attempt[item.PolicyID]) {
				for _, failure := range failures {
					if !slices.Contains(item.Failures, failure) {
						item.Failures = append(item.Failures, failure)
					}
				}
			}
		}
	}
	for i := range items {
		item := &items[i]
		switch {
		case item.applying:
			item.Status = "publishing"
		case len(item.Failures) != 0:
			item.Status = "failed"
		case item.Confirmed != item.Total:
			item.Status = "pending"
		case !item.enabled:
			item.Status = "disabled"
		case item.Total == 0:
			item.Status = "pending"
		default:
			item.Status = "published"
		}
	}
	return items, nil
}

// Look up the newest submitted revision, including entries that were waiting
// for an exit server when the batch failed. A newer submission supersedes the
// failure, and an intentional rollback of a successful batch has no failure.
func (r *Repository) latestPolicyFailure(ctx context.Context, node policyNodeRevisions) (int64, []policyPublicationFailure, error) {
	var revision int64
	var status, code, batchID, batchStatus string
	err := r.Database.QueryRowContext(ctx, `WITH latest AS (
		SELECT revision FROM deployment_targets WHERE node_id=?1 AND revision>?2
		UNION ALL
		SELECT i.revision FROM deployment_batch_items i JOIN deployment_batches b ON b.id=i.batch_id
		WHERE i.node_id=?1 AND i.revision>?2 AND b.status<>'draft'
		ORDER BY revision DESC LIMIT 1
	)
	SELECT l.revision,coalesce(t.status,''),coalesce(t.result_code,''),coalesce(b.id,''),coalesce(b.status,'')
	FROM latest l LEFT JOIN deployment_targets t ON t.node_id=?1 AND t.revision=l.revision
	LEFT JOIN deployment_batch_items i ON i.node_id=?1 AND i.revision=l.revision
	LEFT JOIN deployment_batches b ON b.id=i.batch_id`, node.nodeID, node.running).Scan(&revision, &status, &code, &batchID, &batchStatus)
	if err == sql.ErrNoRows {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	switch batchStatus {
	case "failed", "rolling_back", "rolled_back", "rollback_failed":
		failures, err := r.policyBatchFailures(ctx, batchID)
		return revision, failures, err
	}
	if status == "failed" || status == "rollback" {
		return revision, []policyPublicationFailure{{NodeName: node.name, Revision: revision, Code: code}}, nil
	}
	return 0, nil, nil
}

func (r *Repository) policyBatchFailures(ctx context.Context, batchID string) ([]policyPublicationFailure, error) {
	rows, err := r.Database.QueryContext(ctx, `SELECT n.name,i.revision,
		CASE WHEN i.status='rollback_failed' THEN coalesce(c.result_code,'') ELSE coalesce(t.result_code,'') END,
		i.status='rollback_failed'
		FROM deployment_batch_items i JOIN nodes n ON n.id=i.node_id
		LEFT JOIN deployment_targets t ON t.revision=i.revision AND t.node_id=i.node_id
		LEFT JOIN deployment_commands c ON c.id=i.rollback_command_id
		WHERE i.batch_id=? AND i.status IN ('failed','rollback_failed') ORDER BY i.position`, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var failures []policyPublicationFailure
	for rows.Next() {
		var item policyPublicationFailure
		if err := rows.Scan(&item.NodeName, &item.Revision, &item.Code, &item.Rollback); err != nil {
			return nil, err
		}
		failures = append(failures, item)
	}
	return failures, rows.Err()
}

func (r *Repository) policyPublicationItems(ctx context.Context, ids []string) ([]policyPublication, error) {
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := r.Database.QueryContext(ctx, "SELECT id,enabled FROM policies WHERE id IN (SELECT value FROM json_each(?))", string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []policyPublication{}
	for rows.Next() {
		var item policyPublication
		if err := rows.Scan(&item.PolicyID, &item.enabled); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type publishedPolicyRule struct {
	rule  desiredstate.Policy
	group []desiredstate.OutboundGroup
}

func publicationRules(state desiredstate.State, wanted map[string]bool) map[string]publishedPolicyRule {
	rules := map[string]publishedPolicyRule{}
	for _, rule := range state.Policies {
		if !wanted[rule.ID] {
			continue
		}
		item := publishedPolicyRule{rule: rule}
		if rule.Action.Type == "OutboundGroup" && rule.Action.TargetID == proxy.ServerEgressPolicyGroupID(rule.ID) {
			for _, group := range state.OutboundGroups {
				if group.ID == rule.Action.TargetID {
					item.group = []desiredstate.OutboundGroup{group}
					break
				}
			}
		}
		rules[rule.ID] = item
	}
	return rules
}

// addNode reports whether the unmatched entry needs a terminal failure lookup.
func (p *policyPublication) addNode(wanted, running, pending publishedPolicyRule, hasPending bool) bool {
	if wanted.rule.ID == "" && !running.rule.Enabled && !pending.rule.Enabled {
		return false
	}
	p.Total++
	matches := samePublishedPolicy(wanted, running)
	pendingMatches := hasPending && samePublishedPolicy(wanted, pending)
	if matches && (!hasPending || pendingMatches) {
		p.Confirmed++
	} else if pendingMatches {
		p.applying = true
	}
	return !matches && !pendingMatches
}

func samePublishedPolicy(first, second publishedPolicyRule) bool {
	if !first.rule.Enabled || !second.rule.Enabled {
		return first.rule.Enabled == second.rule.Enabled
	}
	return sameDesiredState(
		desiredstate.State{Policies: []desiredstate.Policy{first.rule}, OutboundGroups: first.group},
		desiredstate.State{Policies: []desiredstate.Policy{second.rule}, OutboundGroups: second.group},
	)
}
