package rules

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

type PersonalLibrary struct {
	Revision int64             `json:"revision"`
	Profiles []PersonalProfile `json:"profiles"`
	Sets     []PersonalSet     `json:"sets"`
}
type PersonalProfile struct {
	Endpoints   []string       `json:"endpoints,omitempty"`
	Description string         `json:"description,omitempty"`
	UIMetadata  map[string]any `json:"uiMetadata,omitempty"`
	CreatedAt   string         `json:"createdAt,omitempty"`
	UpdatedAt   string         `json:"updatedAt,omitempty"`
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Template    Template       `json:"template"`
}
type PersonalSet struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Lines string `json:"lines"`
}

var personalID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

func (s PersonalSet) entries() ([]Rule, error) {
	var out []Rule
	for i, line := range strings.Split(s.Lines, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		kind, payload, ok := strings.Cut(line, ",")
		if !ok {
			payload = kind
			kind = RuleDomainSuffix
		}
		kind = strings.ToUpper(strings.TrimSpace(kind))
		if kind == RuleMatch || kind == RuleSet {
			return nil, fmt.Errorf("%s 第 %d 行不能嵌套规则集或 MATCH", s.Name, i+1)
		}
		r := Rule{Type: kind, Payload: strings.TrimSpace(payload)}
		if err := validatePayload(context.Background(), r, nil, nil); err != nil {
			return nil, fmt.Errorf("%s 第 %d 行：%w", s.Name, i+1, err)
		}
		out = append(out, r)
		if len(out) > MaxRules {
			return nil, fmt.Errorf("%s 超过 %d 条", s.Name, MaxRules)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s 需要至少一行规则", s.Name)
	}
	return out, nil
}

// Inline private lists at their reference position. No personal provider URL
// or user-provided fetch is needed on the server.
func (p PersonalProfile) expanded(sets map[string][]Rule) (Template, error) {
	t := p.Template
	t.PersonalName = p.Name
	t.PersonalEndpoints = p.Endpoints
	t.Rules = nil
	for i, r := range p.Template.Rules {
		if id, ok := strings.CutPrefix(r.Payload, "personal:"); ok && r.Type == RuleSet {
			entries, exists := sets[id]
			if !exists {
				return t, fmt.Errorf("第 %d 条规则引用的个人规则集不存在", i+1)
			}
			if r.NoResolve {
				return t, fmt.Errorf("个人规则集不支持 no-resolve")
			}
			if len(t.Rules)+len(entries) > MaxRules {
				return t, fmt.Errorf("展开后超过 %d 条规则", MaxRules)
			}
			for j, e := range entries {
				e.ID = fmt.Sprintf("set-%d-%d", i, j)
				e.Enabled = r.Enabled
				e.Target = r.Target
				e.Priority = i + 1
				t.Rules = append(t.Rules, e)
			}
		} else {
			r.Priority = i + 1
			t.Rules = append(t.Rules, r)
		}
	}
	return t, nil
}

func (l PersonalLibrary) Resolve(id string) (Template, error) {
	for _, p := range l.Profiles {
		if p.ID != id {
			continue
		}
		sets := map[string][]Rule{}
		for _, s := range l.Sets {
			entries, err := s.entries()
			if err != nil {
				return Template{}, err
			}
			sets[s.ID] = entries
		}
		return p.expanded(sets)
	}
	return Template{}, ErrPersonalMissing
}

var ErrPersonalMissing = fmt.Errorf("个人策略不存在")

func (l PersonalLibrary) Validate(ctx context.Context, services, endpoints map[string]bool) error {
	if l.Profiles == nil || l.Sets == nil {
		return fmt.Errorf("缺少策略或规则集列表")
	}
	sets := map[string][]Rule{}
	names := map[string]bool{}
	for _, s := range l.Sets {
		if !personalID.MatchString(s.ID) || sets[s.ID] != nil || !validName(s.Name) || names[s.Name] {
			return fmt.Errorf("个人规则集名称或标识无效或重复")
		}
		entries, err := s.entries()
		if err != nil {
			return err
		}
		sets[s.ID] = entries
		names[s.Name] = true
	}
	names = map[string]bool{}
	ids := map[string]bool{}
	for _, p := range l.Profiles {
		if !personalID.MatchString(p.ID) || ids[p.ID] || !validName(p.Name) || names[p.Name] {
			return fmt.Errorf("策略名称或标识无效或重复")
		}
		names[p.Name] = true
		ids[p.ID] = true
		allowed := endpoints
		if len(p.Endpoints) > 0 {
			allowed = map[string]bool{}
			for _, key := range p.Endpoints {
				if !endpoints[key] || allowed[key] {
					return fmt.Errorf("%s 的节点不可用或重复，请重新选择", p.Name)
				}
				allowed[key] = true
			}
		}
		for _, g := range p.Template.Groups {
			for _, members := range [][]string{g.Members, g.ExcludeEndpoints} {
				for _, m := range members {
					if strings.HasPrefix(m, "@") && m != MemberAll && !allowed[m] {
						return fmt.Errorf("%s / %s 有不可用的节点，请重新选择", p.Name, g.Name)
					}
				}
			}
		}
		for _, provider := range p.Template.Providers {
			if strings.HasPrefix(provider.Name, "personal:") || strings.HasPrefix(provider.Name, ServicePrefix) || strings.HasPrefix(provider.Name, "qui-service-") {
				return fmt.Errorf("远程规则集使用了保留名称")
			}
		}
		for _, r := range p.Template.Rules {
			if strings.HasPrefix(r.Target, TargetNodePrefix) {
				return fmt.Errorf("请通过策略组选择授权节点")
			}
			if id, ok := strings.CutPrefix(r.Payload, ServicePrefix); ok && r.Type == RuleSet && !services[id] {
				return fmt.Errorf("%s 引用的后台规则集不可用，请重新选择", p.Name)
			}
		}
		t, err := p.expanded(sets)
		if err != nil {
			return fmt.Errorf("%s：%w", p.Name, err)
		}
		if err := Validate(ctx, t, nil); err != nil {
			return fmt.Errorf("%s：%w", p.Name, err)
		}
	}
	return nil
}
