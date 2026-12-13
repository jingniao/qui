package subscription

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"proxycontrol/internal/panel/subscription/rules"
)

func (r *Repository) Personal(ctx context.Context, userID string) (rules.PersonalLibrary, error) {
	var raw string
	var lib rules.PersonalLibrary
	err := r.reader().QueryRowContext(ctx, "SELECT document FROM personal_routing WHERE user_id=?", userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return rules.PersonalLibrary{Profiles: []rules.PersonalProfile{}, Sets: []rules.PersonalSet{}}, nil
	}
	if err != nil {
		return lib, err
	}
	err = json.Unmarshal([]byte(raw), &lib)
	return lib, err
}
func (r *Repository) SavePersonal(ctx context.Context, userID string, lib rules.PersonalLibrary) error {
	prev := lib.Revision
	lib.Revision++
	raw, err := json.Marshal(lib)
	if err != nil {
		return err
	}
	var res sql.Result
	if prev == 0 {
		res, err = r.Database.ExecContext(ctx, "INSERT INTO personal_routing(user_id,revision,document) VALUES(?,?,?) ON CONFLICT(user_id) DO NOTHING", userID, lib.Revision, string(raw))
	} else {
		res, err = r.Database.ExecContext(ctx, "UPDATE personal_routing SET revision=?,document=? WHERE user_id=? AND revision=?", lib.Revision, string(raw), userID, prev)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return rules.ErrConflict
	}
	return err
}

// Clash Verge displays the whole filename. Omit .yaml and prevent a profile
// name from supplying a path or its own download extension.
func personalFileName(name string) string {
	return "qui-" + strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		case '.':
			return '．'
		}
		return r
	}, name)
}

func (s *Service) userTemplate(ctx context.Context, userID, profile string) (rules.Template, error) {
	if profile == "" {
		return s.template(ctx)
	}
	lib, err := s.Repository.Personal(ctx, userID)
	if err != nil {
		return rules.Template{}, err
	}
	template, err := lib.Resolve(profile)
	if err != nil {
		return rules.Template{}, err
	}
	// A disabled or repurposed service must not export its source URLs.
	checked := map[string]bool{}
	for _, rule := range template.Rules {
		if !rule.Enabled || rule.Type != rules.RuleSet {
			continue
		}
		id, ok := strings.CutPrefix(rule.Payload, rules.ServicePrefix)
		if ok && !checked[id] {
			if s.ServiceSetEnabled == nil || !s.ServiceSetEnabled(ctx, id) {
				return rules.Template{}, rules.ErrServiceSetUnavailable
			}
			checked[id] = true
		}
	}
	return template, nil
}
