package subscription

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/subscription/proxy"
	"proxycontrol/internal/panel/subscription/rules"
	"proxycontrol/internal/platform/httpapi"
)

type Candidate struct {
	NodeID       string   `json:"-"` // Internal status lookup only.
	Ref          string   `json:"ref"`
	Name         string   `json:"name"`
	Protocol     string   `json:"protocol"`
	OriginKind   string   `json:"originKind"`
	OriginName   string   `json:"originName"`
	NodeGroupIDs []string `json:"nodeGroupIds"`
}

type Candidates struct {
	Items        []Candidate    `json:"items"`
	User         *candidateUser `json:"user,omitempty"`
	AutoSelected bool           `json:"autoSelected"`
	Diagnostic   string         `json:"diagnostic,omitempty"`
}

type candidateUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Service) Candidates(ctx context.Context, userID string) (Candidates, error) {
	return s.candidates(ctx, userID, false)
}

// PersonalCandidates is the portal editor's grant list, independent of
// delivery readiness. Rendering and admin previews still use collect.
func (s *Service) PersonalCandidates(ctx context.Context, userID string) (Candidates, error) {
	if userID == "" {
		return Candidates{}, errors.New("missing portal user")
	}
	return s.candidates(ctx, userID, true)
}

func (s *Service) candidates(ctx context.Context, userID string, personal bool) (Candidates, error) {
	result := Candidates{Items: []Candidate{}, AutoSelected: userID == ""}
	userID, err := s.previewUser(ctx, userID)
	if err != nil {
		return result, err
	}
	if userID == "" {
		result.Diagnostic = noPreviewUser
		return result, nil
	}
	account, viewer, err := s.account(ctx, userID, "")
	if err != nil {
		return result, err
	}
	var endpoints []proxy.Proxy
	if personal {
		// Read published names and imported endpoints before availability
		// filtering. No client-chain clones are needed for selection.
		viewer.RouteAvailability = s.Availability != nil
		endpoints, _, err = s.sources().Collect(ctx, viewer)
	} else {
		endpoints, _, err = s.collect(ctx, viewer)
	}
	if err != nil {
		return result, err
	}
	names, err := s.ImportNames.Names(ctx)
	if err != nil {
		return result, err
	}
	result.User = &candidateUser{ID: account.ID, Name: account.Username}
	seen := map[string]bool{}
	for _, endpoint := range endpoints {
		if endpoint.ClientChain != "" {
			continue
		}
		ref := rules.EndpointRef(endpoint)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		kind, _, _ := strings.Cut(ref, ":")
		name := endpoint.Origin.Node.Name
		if kind == "import" {
			name = names[strings.TrimPrefix(endpoint.Origin.Source, "import:")]
		}
		result.Items = append(result.Items, Candidate{NodeID: endpoint.Origin.Node.ID, Ref: ref, Name: endpoint.Name, Protocol: endpoint.Protocol, OriginKind: kind, OriginName: name, NodeGroupIDs: candidateGroups(endpoint.Origin)})
	}
	if personal {
		grants, err := node.RoutingGrants(ctx, s.Repository.reader(), account.ID)
		if err != nil {
			return Candidates{}, err
		}
		// Prefer existing subscription names. Merge grants across groups
		// for entries still awaiting their first usable credential.
		pending := map[string]int{}
		for _, g := range grants {
			ref := g.Kind + ":" + g.ID
			if seen[ref] || !viewer.AllowsProtocol(g.Protocol) || !viewer.GrantsGroup(g.GroupID) {
				continue
			}
			index, ok := pending[ref]
			if !ok {
				index = len(result.Items)
				pending[ref] = index
				result.Items = append(result.Items, Candidate{NodeID: g.NodeID, Ref: ref, Name: g.Name, Protocol: g.Protocol, OriginKind: g.Kind, OriginName: g.OriginName})
			}
			c := &result.Items[index]
			c.NodeGroupIDs = append(c.NodeGroupIDs, g.GroupID)
		}
	}
	return result, nil
}

func candidateGroups(origin proxy.Origin) []string {
	groups := []string{}
	for _, label := range origin.Labels {
		if id, ok := strings.CutPrefix(label, "nodeGroup:"); ok {
			groups = append(groups, id)
		}
	}
	return groups
}

func (h *Handler) candidates(w http.ResponseWriter, r *http.Request) {
	result, err := h.Service.Candidates(r.Context(), r.URL.Query().Get("userId"))
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpapi.JSON(w, http.StatusOK, result)
}

const noPreviewUser = "没有已授权节点组的有效用户"

// previewUser selects the same authorized account for candidates and previews.
func (s *Service) previewUser(ctx context.Context, userID string) (string, error) {
	if userID == "" {
		for page := 1; ; page++ {
			users, total, err := s.CandidateUsers.List(ctx, "", page, 100)
			if err != nil {
				return "", err
			}
			for _, account := range users {
				if account.Active(time.Now()) && len(account.NodeGroupIDs) > 0 {
					userID = account.ID
					break
				}
			}
			if userID != "" || page*100 >= total {
				break
			}
		}
	}
	return userID, nil
}
