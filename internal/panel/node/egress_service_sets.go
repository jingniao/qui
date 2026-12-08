package node

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"proxycontrol/pkg/contracts/desiredstate"
	sharedpolicy "proxycontrol/pkg/contracts/policy"
)

// NormalizeEgressList validates and normalizes a core outbound or inbound
// egress list: at most 2000 hand-written entries, entries valid for a node
// list, at most 32 distinct rule sets, and not empty. label names the list in
// the error message.
func NormalizeEgressList(list StoredEgressList, label string) (StoredEgressList, error) {
	serviceIDs, err := normalizeServiceIDs(list.ServiceIDs)
	if err != nil {
		return StoredEgressList{}, err
	}
	desired := list.desired()
	if desired.Count() == 0 && len(serviceIDs) == 0 {
		return StoredEgressList{}, settingsError(label + "至少填写一条规则或选择一个规则集")
	}
	if desired.Count() > desiredstate.MaxPolicyMatchers {
		return StoredEgressList{}, settingsError(label + "手写条目不能超过 2000 条")
	}
	if err := sharedpolicy.ValidateInlineEgressList(desired); err != nil {
		return StoredEgressList{}, settingsError(label + "无效：" + err.Error())
	}
	return StoredEgressList{
		Domains:    desired.Domains,
		Suffixes:   desired.Suffixes,
		Keywords:   desired.Keywords,
		CIDRs:      desired.CIDRs,
		ServiceIDs: serviceIDs,
	}.normalized(), nil
}

// ValidateEgressServiceSetsTx requires every referenced rule set to exist, be
// enabled and serve egress lists. For the server host list (host) a set must
// also have no external source; its suffix, keyword and wildcard entries are
// left out when the list is expanded, because nftables matches by address.
func ValidateEgressServiceSetsTx(ctx context.Context, tx *sql.Tx, ids []string, host bool) error {
	for _, serviceID := range ids {
		var name, purpose string
		var enabled bool
		err := tx.QueryRowContext(ctx, "SELECT name,purpose,enabled FROM service_sets WHERE id=?", serviceID).Scan(&name, &purpose, &enabled)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !enabled) {
			return settingsError("名单引用的规则集不存在或已停用")
		}
		if err != nil {
			return err
		}
		if purpose != ServicePurposeEgressList {
			return ServicePurposeMismatch(name, purpose)
		}
		if !host {
			continue
		}
		compatible, err := HostListServiceSetCompatibleTx(ctx, tx, serviceID)
		if err != nil {
			return err
		}
		if !compatible {
			return settingsError(fmt.Sprintf("规则集「%s」含外部来源，服务器出站名单不能引用", name))
		}
	}
	return nil
}

// HostListServiceSetCompatibleTx checks that a rule set has no external source,
// the one kind of content a server host list cannot use.
func HostListServiceSetCompatibleTx(ctx context.Context, tx *sql.Tx, serviceID string) (bool, error) {
	var compatible bool
	err := tx.QueryRowContext(ctx, "SELECT NOT EXISTS (SELECT 1 FROM service_set_sources WHERE service_id=?)", serviceID).Scan(&compatible)
	return compatible, err
}

// checkHostListTx applies the host list limits to the hand-written entries
// together with the exact domains and CIDRs of every referenced rule set,
// counted once each, and refuses a list left with no usable entry.
func checkHostListTx(ctx context.Context, tx *sql.Tx, list StoredEgressList) error {
	domains := make(map[string]bool, len(list.Domains))
	cidrs := make(map[string]bool, len(list.CIDRs))
	for _, value := range list.Domains {
		domains[value] = true
	}
	for _, value := range list.CIDRs {
		cidrs[value] = true
	}
	if len(list.ServiceIDs) > 0 {
		ids, err := json.Marshal(list.ServiceIDs)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT kind,value FROM service_set_entries WHERE (kind='cidr' OR (kind='domain' AND instr(value,'*')=0)) AND service_id IN (SELECT value FROM json_each(?))", string(ids))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kind, value string
			if err := rows.Scan(&kind, &value); err != nil {
				return err
			}
			if kind == "domain" {
				domains[strings.ToLower(value)] = true
			} else {
				cidrs[value] = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if len(domains)+len(cidrs) == 0 {
		return settingsError("服务器出站名单没有可用条目：所选规则集只有域名后缀、关键字或通配符域名，服务器名单只用其中的精确域名和 IP")
	}
	if len(domains)+len(cidrs) > desiredstate.MaxHostListEntries {
		return settingsError("服务器出站名单（含规则集）不能超过 1000 条")
	}
	if len(domains) > desiredstate.MaxHostListDomains {
		return settingsError("服务器出站名单（含规则集）域名不能超过 256 个")
	}
	return nil
}

// The proxy module stores inbound egress lists in the same shape and mode
// encoding as the node's lists.

func EmptyStoredEgressList() StoredEgressList { return emptyStoredEgressList() }

func DecodeStoredEgressList(raw string) (StoredEgressList, error) {
	return decodeStoredEgressList(raw)
}

func EncodeStoredEgressList(mode string, list StoredEgressList) (string, error) {
	return encodeStoredEgressList(mode, list)
}

func DBToEgressMode(raw string) string { return dbToEgressMode(raw) }

func EgressModeToDB(mode string) string { return egressModeToDB(mode) }

func ValidEgressMode(mode string) bool { return validEgressMode(mode) }

// Desired returns the hand-written entries; referenced rule sets are expanded
// by the policy module.
func (l StoredEgressList) Desired() *desiredstate.EgressList { return l.desired() }
