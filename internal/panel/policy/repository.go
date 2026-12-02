package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/platform/id"
	"proxycontrol/internal/platform/vault"
	"proxycontrol/pkg/contracts/desiredstate"
	shared "proxycontrol/pkg/contracts/policy"
	"strings"
	"time"
)

var ErrNotFound = errors.New("policy or service set not found")

type Repository struct {
	Database         *sql.DB
	Vault            *vault.Vault
	ClientReferences ClientReferenceReader
}

type ClientReferenceReader interface {
	ServiceSetReferences(context.Context, *sql.Tx, string) ([]ClientProfileReference, error)
}
type RuleReference struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}
type ClientProfileReference struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Active bool            `json:"active"`
	Rules  []RuleReference `json:"rules"`
}
type NodePolicyReference struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}
type NodeReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type ServiceReferences struct {
	NodePolicies   []NodePolicyReference    `json:"nodePolicies"`
	ClientProfiles []ClientProfileReference `json:"clientProfiles"`
	Nodes          []NodeReference          `json:"nodes"`
	HostLists      []NodeReference          `json:"hostLists"`
	Inbounds       []InboundReference       `json:"inbounds"`
}

// InboundReference is an inbound whose egress list references a rule set.
type InboundReference struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	NodeID   string `json:"nodeId"`
	NodeName string `json:"nodeName"`
}

// Any reports whether anything references the rule set.
func (r ServiceReferences) Any() bool {
	return len(r.NodePolicies) > 0 || len(r.ClientProfiles) > 0 || len(r.Nodes) > 0 || len(r.HostLists) > 0 || len(r.Inbounds) > 0
}

type ServiceReferencedError struct {
	References    ServiceReferences
	PurposeChange bool
}

func (e *ServiceReferencedError) Error() string {
	if e.PurposeChange {
		return "规则集仍被引用，请先移除引用后再修改用途"
	}
	return "规则集仍被引用，请先移除引用后再删除"
}

const DisabledServiceWarning = "禁用后规则集下载返回 404；客户端可能继续使用缓存或报告错误，不会立即停止使用缓存规则。"

type Record struct {
	desiredstate.Policy
	Remark    string `json:"remark"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}
type Input struct {
	Name     string                      `json:"name"`
	Priority int                         `json:"priority"`
	Enabled  bool                        `json:"enabled"`
	Scope    desiredstate.Scope          `json:"scope"`
	Match    desiredstate.Match          `json:"match"`
	Action   desiredstate.Action         `json:"action"`
	Logging  *desiredstate.PolicyLogging `json:"logging"`
	Timezone string                      `json:"timezone"`
	Remark   string                      `json:"remark"`
}
type ServiceSet struct {
	References  *ServiceReferences `json:"references,omitempty"`
	Warning     string             `json:"warning,omitempty"`
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Builtin     bool               `json:"builtin"`
	Purpose     string             `json:"purpose"`
	Version     int                `json:"version"`
	Enabled     bool               `json:"enabled"`
	Description string             `json:"description"`
	Domains     []string           `json:"domains"`
	Suffixes    []string           `json:"suffixes"`
	Keywords    []string           `json:"keywords"`
	CIDRs       []string           `json:"cidrs"`
	Sources     []ExternalSource   `json:"sources"`
	// AutoRefresh: an enabled node policy refers to this enabled set, so the
	// panel refreshes its yaml/text sources on their interval (v1.5.2).
	AutoRefresh bool   `json:"autoRefresh"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}
type ServiceInput struct {
	Name        string         `json:"name"`
	Purpose     string         `json:"purpose"`
	Enabled     bool           `json:"enabled"`
	Description string         `json:"description"`
	Domains     []string       `json:"domains"`
	Suffixes    []string       `json:"suffixes"`
	Keywords    []string       `json:"keywords"`
	CIDRs       []string       `json:"cidrs"`
	Sources     *[]SourceInput `json:"sources,omitempty"`
}

func timestamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }
func (i Input) Rule(ruleID string) desiredstate.Policy {
	return desiredstate.Policy{ID: ruleID, Name: i.Name, Priority: i.Priority, Enabled: i.Enabled, Scope: i.Scope, Match: i.Match, Action: i.Action, Logging: i.Logging, Timezone: i.Timezone}
}

const columns = "id,name,priority,enabled,scope_json,match_json,action_json,logging_json,timezone,remark,created_at,updated_at"

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Record, error) {
	var record Record
	var scope, match, action, logging string
	err := row.Scan(&record.ID, &record.Name, &record.Priority, &record.Enabled, &scope, &match, &action, &logging, &record.Timezone, &record.Remark, &record.CreatedAt, &record.UpdatedAt)
	if err != nil {
		return record, err
	}
	for _, field := range []struct {
		data   string
		target any
	}{{scope, &record.Scope}, {match, &record.Match}, {action, &record.Action}, {logging, &record.Logging}} {
		if err := json.Unmarshal([]byte(field.data), field.target); err != nil {
			return record, err
		}
	}
	return record, nil
}
func (r *Repository) Get(ctx context.Context, ruleID string) (Record, error) {
	record, err := scan(r.Database.QueryRowContext(ctx, "SELECT "+columns+" FROM policies WHERE id=?", ruleID))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return record, err
}
func (r *Repository) List(ctx context.Context, keyword string, page, size int) ([]Record, int, error) {
	search := "%" + keyword + "%"
	var count int
	if err := r.Database.QueryRowContext(ctx, "SELECT count(*) FROM policies WHERE name LIKE ?", search).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := r.Database.QueryContext(ctx, "SELECT "+columns+" FROM policies WHERE name LIKE ? ORDER BY priority,id LIMIT ? OFFSET ?", search, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	records := []Record{}
	for rows.Next() {
		record, err := scan(rows)
		if err != nil {
			return nil, 0, err
		}
		records = append(records, record)
	}
	return records, count, rows.Err()
}
func (r *Repository) Rules(ctx context.Context, publicationIDs map[string]bool) ([]desiredstate.Policy, error) {
	records, count, err := r.List(ctx, "", 1, 512)
	if err != nil {
		return nil, err
	}
	if count > 512 {
		return nil, errors.New("policy limit exceeded")
	}
	rules := []desiredstate.Policy{}
	for _, record := range records {
		if (publicationIDs == nil && record.Enabled) || publicationIDs[record.ID] {
			rules = append(rules, record.Policy)
		}
	}
	return rules, nil
}
func (r *Repository) Save(ctx context.Context, ruleID string, input Input) (Record, error) {
	create := ruleID == ""
	if create {
		var err error
		ruleID, err = id.New()
		if err != nil {
			return Record{}, err
		}
	} else {
		if _, err := r.Get(ctx, ruleID); err != nil {
			return Record{}, err
		}
	}
	rule := input.Rule(ruleID)
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" || len(input.Remark) > 1024 {
		return Record{}, errors.New("policy name required or remark too long")
	}
	if err := validateNodePolicy(&rule, shared.Validate); err != nil {
		return Record{}, err
	}
	scope, _ := json.Marshal(rule.Scope)
	match, _ := json.Marshal(rule.Match)
	action, _ := json.Marshal(rule.Action)
	logging, _ := json.Marshal(rule.Logging)
	now := timestamp()
	var err error
	if create {
		var count int
		if err := r.Database.QueryRowContext(ctx, "SELECT count(*) FROM policies").Scan(&count); err != nil {
			return Record{}, err
		}
		if count >= 512 {
			return Record{}, errors.New("policy limit reached")
		}
		_, err = r.Database.ExecContext(ctx, "INSERT INTO policies(id,name,priority,enabled,scope_json,match_json,action_json,logging_json,timezone,remark,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", ruleID, rule.Name, rule.Priority, rule.Enabled, string(scope), string(match), string(action), string(logging), rule.Timezone, input.Remark, now, now)
	} else {
		_, err = r.Database.ExecContext(ctx, "UPDATE policies SET name=?,priority=?,enabled=?,scope_json=?,match_json=?,action_json=?,logging_json=?,timezone=?,remark=?,updated_at=? WHERE id=?", rule.Name, rule.Priority, rule.Enabled, string(scope), string(match), string(action), string(logging), rule.Timezone, input.Remark, now, ruleID)
	}
	if err != nil {
		return Record{}, err
	}
	return r.Get(ctx, ruleID)
}
func (r *Repository) Delete(ctx context.Context, ruleID string) error {
	if _, err := r.Get(ctx, ruleID); err != nil {
		return err
	}
	_, err := r.Database.ExecContext(ctx, "DELETE FROM policies WHERE id=?", ruleID)
	return err
}
func (r *Repository) Service(ctx context.Context, serviceID string) (ServiceSet, error) {
	service := ServiceSet{Domains: []string{}, Suffixes: []string{}, Keywords: []string{}, CIDRs: []string{}, Sources: []ExternalSource{}}
	err := r.Database.QueryRowContext(ctx, "SELECT id,name,builtin,purpose,version,enabled,description,created_at,updated_at FROM service_sets WHERE id=?", serviceID).Scan(&service.ID, &service.Name, &service.Builtin, &service.Purpose, &service.Version, &service.Enabled, &service.Description, &service.CreatedAt, &service.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return service, ErrNotFound
	}
	if err != nil {
		return service, err
	}
	rows, err := r.Database.QueryContext(ctx, "SELECT kind,value FROM service_set_entries WHERE service_id=? ORDER BY kind,value", serviceID)
	if err != nil {
		return service, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, value string
		if err := rows.Scan(&kind, &value); err != nil {
			return service, err
		}
		switch kind {
		case "domain":
			service.Domains = append(service.Domains, value)
		case "suffix":
			service.Suffixes = append(service.Suffixes, value)
		case "keyword":
			service.Keywords = append(service.Keywords, value)
		case "cidr":
			service.CIDRs = append(service.CIDRs, value)
		}
	}
	if err := rows.Err(); err != nil {
		return service, err
	}
	srcRows, err := r.Database.QueryContext(ctx,
		`SELECT id, url, format, behavior, interval_seconds, last_status, last_error_code, last_fetch_at, last_success_at, entry_count, skipped_count, xray_url, xray_tag
		 FROM service_set_sources WHERE service_id=? ORDER BY position ASC`, serviceID)
	if err != nil {
		return service, err
	}
	defer srcRows.Close()
	for srcRows.Next() {
		var src ExternalSource
		var lastFetch, lastSuccess sql.NullString
		if err := srcRows.Scan(&src.ID, &src.URL, &src.Format, &src.Behavior, &src.IntervalSeconds, &src.LastStatus, &src.LastErrorCode, &lastFetch, &lastSuccess, &src.EntryCount, &src.SkippedCount, &src.XrayURL, &src.XrayTag); err != nil {
			return service, err
		}
		if lastFetch.Valid {
			src.LastFetchAt = &lastFetch.String
		}
		if lastSuccess.Valid {
			src.LastSuccessAt = &lastSuccess.String
		}
		src.NodeUsable, src.ClientUsable = sourceUsability(src.Format)
		service.Sources = append(service.Sources, src)
	}
	if err := srcRows.Err(); err != nil {
		return service, err
	}
	err = r.Database.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM service_sets s WHERE s.id=? AND s.enabled=1 AND "+referencedByEnabledPolicy+")", serviceID).Scan(&service.AutoRefresh)
	return service, err
}

// Services lists rule sets; purpose "" lists both purposes.
func (r *Repository) Services(ctx context.Context, purpose string, page, size int) ([]ServiceSet, int, error) {
	var count int
	if err := r.Database.QueryRowContext(ctx, "SELECT count(*) FROM service_sets WHERE ?='' OR purpose=?", purpose, purpose).Scan(&count); err != nil {
		return nil, 0, err
	}
	rows, err := r.Database.QueryContext(ctx, "SELECT id FROM service_sets WHERE ?='' OR purpose=? ORDER BY builtin DESC,name,id LIMIT ? OFFSET ?", purpose, purpose, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, err
	}
	services := []ServiceSet{}
	for _, id := range ids {
		service, err := r.Service(ctx, id)
		if err != nil {
			return nil, 0, err
		}
		services = append(services, service)
	}
	return services, count, nil
}
func (r *Repository) SaveService(ctx context.Context, serviceID string, input ServiceInput) (ServiceSet, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 120 || len(input.Description) > 1024 {
		return ServiceSet{}, errors.New("invalid service name or description")
	}
	rule := desiredstate.Policy{ID: "service", Name: input.Name, Match: desiredstate.Match{Domains: input.Domains, Suffixes: input.Suffixes, CIDRs: input.CIDRs}, Action: desiredstate.Action{Type: "Direct"}}
	if err := shared.Validate(&rule); err != nil {
		return ServiceSet{}, err
	}
	if len(input.Keywords) > 1000 {
		return ServiceSet{}, errors.New("keywords limit exceeded")
	}
	for _, kw := range input.Keywords {
		if _, err := shared.Keyword(kw); err != nil {
			return ServiceSet{}, err
		}
	}
	if input.Purpose != "" && input.Purpose != node.ServicePurposeRouting && input.Purpose != node.ServicePurposeEgressList {
		return ServiceSet{}, errors.New("invalid service set purpose")
	}
	create := serviceID == ""
	entriesCount := len(rule.Match.Domains) + len(rule.Match.Suffixes) + len(rule.Match.CIDRs) + len(input.Keywords)
	sourcesCount := 0
	if input.Sources != nil {
		sourcesCount = len(*input.Sources)
	} else if !create {
		_ = r.Database.QueryRowContext(ctx, "SELECT count(*) FROM service_set_sources WHERE service_id=?", serviceID).Scan(&sourcesCount)
	}
	if entriesCount+sourcesCount == 0 {
		return ServiceSet{}, errors.New("service needs at least one domain, keyword, CIDR or external source")
	}
	if create {
		var err error
		serviceID, err = id.New()
		if err != nil {
			return ServiceSet{}, err
		}
		if input.Purpose == "" {
			input.Purpose = node.ServicePurposeRouting
		}
	}
	purposeChanged := false
	if !create {
		existing, err := r.Service(ctx, serviceID)
		if err != nil {
			return ServiceSet{}, err
		}
		// An update that omits the purpose keeps it.
		if input.Purpose == "" {
			input.Purpose = existing.Purpose
		}
		purposeChanged = input.Purpose != existing.Purpose
		if purposeChanged && existing.Builtin {
			return ServiceSet{}, errors.New("内置规则集的用途不能修改")
		}
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return ServiceSet{}, err
	}
	defer tx.Rollback()
	if purposeChanged {
		refs, err := r.serviceReferences(ctx, tx, serviceID)
		if err != nil {
			return ServiceSet{}, err
		}
		if refs.Any() {
			return ServiceSet{}, &ServiceReferencedError{References: refs, PurposeChange: true}
		}
	}
	now := timestamp()
	if create {
		_, err = tx.ExecContext(ctx, "INSERT INTO service_sets(id,name,builtin,purpose,enabled,description,created_at,updated_at) VALUES(?,?,0,?,?,?,?,?)", serviceID, input.Name, input.Purpose, input.Enabled, input.Description, now, now)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE service_sets SET name=?,purpose=?,enabled=?,description=?,version=version+1,updated_at=? WHERE id=?", input.Name, input.Purpose, input.Enabled, input.Description, now, serviceID)
	}
	if err != nil {
		return ServiceSet{}, errors.New("service name already exists")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM service_set_entries WHERE service_id=?", serviceID); err != nil {
		return ServiceSet{}, err
	}
	for _, entries := range []struct {
		kind   string
		values []string
	}{{"domain", rule.Match.Domains}, {"suffix", rule.Match.Suffixes}, {"cidr", rule.Match.CIDRs}, {"keyword", input.Keywords}} {
		seen := map[string]bool{}
		for _, value := range entries.values {
			if seen[value] {
				continue
			}
			seen[value] = true
			if _, err := tx.ExecContext(ctx, "INSERT INTO service_set_entries(service_id,kind,value) VALUES(?,?,?)", serviceID, entries.kind, value); err != nil {
				return ServiceSet{}, err
			}
		}
	}
	if input.Sources != nil {
		if err := r.saveSourcesTx(ctx, tx, serviceID, *input.Sources); err != nil {
			return ServiceSet{}, err
		}
	}
	refs, err := r.serviceReferences(ctx, tx, serviceID)
	if err != nil {
		return ServiceSet{}, err
	}
	if input.Purpose == node.ServicePurposeEgressList && len(refs.HostLists) > 0 {
		if err := hostListCompatibleTx(ctx, tx, serviceID, refs.HostLists); err != nil {
			return ServiceSet{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ServiceSet{}, err
	}
	service, err := r.Service(ctx, serviceID)
	service.References = &refs
	if !service.Enabled && refs.Any() {
		service.Warning = DisabledServiceWarning
	}
	return service, err
}
func (r *Repository) ServiceReferences(ctx context.Context, serviceID string) (ServiceReferences, error) {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return ServiceReferences{}, err
	}
	defer tx.Rollback()
	var exists string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM service_sets WHERE id=?", serviceID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return ServiceReferences{}, ErrNotFound
	} else if err != nil {
		return ServiceReferences{}, err
	}
	return r.serviceReferences(ctx, tx, serviceID)
}
func (r *Repository) serviceReferences(ctx context.Context, tx *sql.Tx, serviceID string) (ServiceReferences, error) {
	refs := ServiceReferences{NodePolicies: []NodePolicyReference{}, ClientProfiles: []ClientProfileReference{}, Nodes: []NodeReference{}, HostLists: []NodeReference{}, Inbounds: []InboundReference{}}
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+" FROM policies ORDER BY priority,id")
	if err != nil {
		return refs, err
	}
	for rows.Next() {
		rule, err := scan(rows)
		if err != nil {
			rows.Close()
			return refs, err
		}
		for _, id := range rule.Match.ServiceIDs {
			if id == serviceID {
				refs.NodePolicies = append(refs.NodePolicies, NodePolicyReference{ID: rule.ID, Name: rule.Name, Enabled: rule.Enabled})
				break
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return refs, err
	}
	nodeRows, err := tx.QueryContext(ctx, "SELECT id,name,outbound_source_list_json,host_source_list_json FROM nodes WHERE coalesce(deleted_at,'')='' ORDER BY created_at,id")
	if err != nil {
		return refs, err
	}
	for nodeRows.Next() {
		var nodeID, nodeName, listJSON, hostJSON string
		if err := nodeRows.Scan(&nodeID, &nodeName, &listJSON, &hostJSON); err != nil {
			nodeRows.Close()
			return refs, err
		}
		listed, err := listReferences(listJSON, serviceID)
		if err != nil {
			nodeRows.Close()
			return refs, err
		}
		if listed {
			refs.Nodes = append(refs.Nodes, NodeReference{ID: nodeID, Name: nodeName})
		}
		if listed, err = listReferences(hostJSON, serviceID); err != nil {
			nodeRows.Close()
			return refs, err
		}
		if listed {
			refs.HostLists = append(refs.HostLists, NodeReference{ID: nodeID, Name: nodeName})
		}
	}
	err = nodeRows.Err()
	nodeRows.Close()
	if err != nil {
		return refs, err
	}
	if refs.Inbounds, err = inboundListReferences(ctx, tx, serviceID); err != nil {
		return refs, err
	}
	if r.ClientReferences != nil {
		refs.ClientProfiles, err = r.ClientReferences.ServiceSetReferences(ctx, tx, serviceID)
	}
	return refs, err
}
func (r *Repository) DeleteService(ctx context.Context, serviceID string) error {
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existingID string
	if err := tx.QueryRowContext(ctx, "SELECT id FROM service_sets WHERE id=?", serviceID).Scan(&existingID); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	refs, err := r.serviceReferences(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	if refs.Any() {
		return &ServiceReferencedError{References: refs}
	}
	// Concurrent profile saves validate through a separate module read and can race with deletion.
	if _, err := tx.ExecContext(ctx, "DELETE FROM service_sets WHERE id=?", serviceID); err != nil {
		return err
	}
	return tx.Commit()
}
