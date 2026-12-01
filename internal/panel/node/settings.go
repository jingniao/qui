package node

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
	sharedpolicy "proxycontrol/pkg/contracts/policy"
)

var ErrSettings = errors.New("invalid node settings")

const maxEgressListServiceIDs = 32

// SettingsError wraps ErrSettings with a user-facing reason while preserving
// errors.Is(err, ErrSettings).
type SettingsError struct {
	Message string
}

func (e *SettingsError) Error() string { return e.Message }
func (e *SettingsError) Unwrap() error { return ErrSettings }

func settingsError(message string) error {
	return &SettingsError{Message: message}
}

type SettingsInput struct {
	Name               string
	Enabled            bool
	AllowSubscription  *bool
	Maintenance        *bool
	PublicIP           *string
	PublicIPSelected   *string
	ConnectHost        *string
	OutboundSourceIP   *string
	OutboundInterface  *string
	HostSourceIPv4     *string
	HostSourceIPv6     *string
	OutboundSourceMode *string
	OutboundSourceList *StoredEgressList
	HostSourceMode     *string
	HostSourceList     *StoredEgressList
}

type storedNetwork struct {
	OutboundSourceIP   string
	OutboundInterface  string
	HostSourceIPv4     string
	HostSourceIPv6     string
	OutboundSourceMode string
	OutboundSourceList StoredEgressList
	HostSourceMode     string
	HostSourceList     StoredEgressList
}

func validEgressMode(mode string) bool {
	return mode == desiredstate.EgressModeAll || mode == desiredstate.EgressModeOnlyListed || mode == desiredstate.EgressModeExceptListed
}

func normalizeServiceIDs(raw []string) ([]string, error) {
	seen := make(map[string]struct{}, len(raw))
	deduped := make([]string, 0, len(raw))
	for _, value := range raw {
		id := strings.TrimSpace(value)
		if id == "" {
			return nil, settingsError("名单引用的规则集无效")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		deduped = append(deduped, id)
		if len(deduped) > maxEgressListServiceIDs {
			return nil, settingsError("名单引用的规则集不能超过 32 个")
		}
	}
	return deduped, nil
}

// networkSettings merges the optional outbound-network overrides carried by the
// input with the stored values, normalizes the destination lists and validates
// the result against the same contract the Agent enforces.
func networkSettings(stored storedNetwork, input SettingsInput) (storedNetwork, error) {
	if input.OutboundSourceIP != nil {
		stored.OutboundSourceIP = strings.TrimSpace(*input.OutboundSourceIP)
	}
	if input.OutboundInterface != nil {
		stored.OutboundInterface = strings.TrimSpace(*input.OutboundInterface)
	}
	if input.HostSourceIPv4 != nil {
		stored.HostSourceIPv4 = strings.TrimSpace(*input.HostSourceIPv4)
	}
	if input.HostSourceIPv6 != nil {
		stored.HostSourceIPv6 = strings.TrimSpace(*input.HostSourceIPv6)
	}
	if input.OutboundSourceMode != nil {
		stored.OutboundSourceMode = strings.TrimSpace(*input.OutboundSourceMode)
	}
	if input.OutboundSourceList != nil {
		stored.OutboundSourceList = *input.OutboundSourceList
	}
	if input.HostSourceMode != nil {
		stored.HostSourceMode = strings.TrimSpace(*input.HostSourceMode)
	}
	if input.HostSourceList != nil {
		stored.HostSourceList = *input.HostSourceList
	}
	if err := (desiredstate.Network{OutboundSourceIP: stored.OutboundSourceIP}).Validate(); err != nil {
		return storedNetwork{}, settingsError("核心出站源 IP 无效")
	}
	if err := (desiredstate.Network{OutboundInterface: stored.OutboundInterface}).Validate(); err != nil {
		return storedNetwork{}, settingsError("核心出站网卡无效")
	}
	if err := (desiredstate.Network{HostSourceIPv4: stored.HostSourceIPv4}).Validate(); err != nil {
		return storedNetwork{}, settingsError("服务器强制出站 IPv4 无效")
	}
	if err := (desiredstate.Network{HostSourceIPv6: stored.HostSourceIPv6}).Validate(); err != nil {
		return storedNetwork{}, settingsError("服务器强制出站 IPv6 无效")
	}
	if !validEgressMode(stored.OutboundSourceMode) {
		return storedNetwork{}, settingsError("核心出站 IP 使用方式无效")
	}
	if stored.OutboundSourceMode == desiredstate.EgressModeAll {
		stored.OutboundSourceList = emptyStoredEgressList()
	} else {
		if stored.OutboundSourceIP == "" {
			return storedNetwork{}, settingsError("名单模式需要先填写核心出站源 IP")
		}
		serviceIDs, err := normalizeServiceIDs(stored.OutboundSourceList.ServiceIDs)
		if err != nil {
			return storedNetwork{}, err
		}
		list := stored.OutboundSourceList.desired()
		if list.Count() == 0 && len(serviceIDs) == 0 {
			return storedNetwork{}, settingsError("核心出站名单至少填写一条规则或选择一个规则集")
		}
		if list.Count() > desiredstate.MaxPolicyMatchers {
			return storedNetwork{}, settingsError("核心出站名单手写条目不能超过 2000 条")
		}
		if err := sharedpolicy.ValidateEgressList(list, false); err != nil {
			return storedNetwork{}, settingsError("核心出站名单无效：" + err.Error())
		}
		stored.OutboundSourceList = StoredEgressList{
			Domains:    list.Domains,
			Suffixes:   list.Suffixes,
			Keywords:   list.Keywords,
			CIDRs:      list.CIDRs,
			ServiceIDs: serviceIDs,
		}.normalized()
	}
	if !validEgressMode(stored.HostSourceMode) {
		return storedNetwork{}, settingsError("服务器出站 IP 使用方式无效")
	}
	if stored.HostSourceMode == desiredstate.EgressModeAll {
		stored.HostSourceList = emptyStoredEgressList()
	} else {
		if stored.HostSourceIPv4 == "" && stored.HostSourceIPv6 == "" {
			return storedNetwork{}, settingsError("名单模式需要先填写服务器强制出站 IP")
		}
		if len(stored.HostSourceList.ServiceIDs) > 0 || len(stored.HostSourceList.Suffixes) > 0 || len(stored.HostSourceList.Keywords) > 0 {
			return storedNetwork{}, settingsError("服务器名单只能写域名和 IP/CIDR")
		}
		list := stored.HostSourceList.desired()
		if list.Count() == 0 {
			return storedNetwork{}, settingsError("服务器出站名单不能为空")
		}
		if list.Count() > desiredstate.MaxHostListEntries {
			return storedNetwork{}, settingsError("服务器出站名单不能超过 1000 条")
		}
		if len(list.Domains) > desiredstate.MaxHostListDomains {
			return storedNetwork{}, settingsError("服务器出站名单域名不能超过 256 个")
		}
		for _, value := range list.CIDRs {
			if addr, err := netip.ParseAddr(value); err == nil && addr.Zone() != "" {
				return storedNetwork{}, settingsError("服务器名单不支持带区域标识的 IPv6 地址")
			}
		}
		if err := sharedpolicy.ValidateEgressList(list, true); err != nil {
			return storedNetwork{}, settingsError("服务器出站名单无效：" + err.Error())
		}
		stored.HostSourceList = StoredEgressList{
			Domains: list.Domains,
			CIDRs:   list.CIDRs,
		}.normalized()
	}
	// Every rule of desiredstate.Network.Validate was checked above. A node list
	// that only references service sets is completed when they are expanded at
	// publication time, so the merged value is not run through Validate here.
	return stored, nil
}

func validateEnabledServiceSetsTx(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, serviceID := range ids {
		var enabled bool
		err := tx.QueryRowContext(ctx, "SELECT enabled FROM service_sets WHERE id=?", serviceID).Scan(&enabled)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !enabled) {
			return settingsError("名单引用的规则集不存在或已停用")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Optional fields are merged with the transaction's current values, not a
// stale HTTP read. Every field commits together, including enabled/status.
//
// A public IP the Owner types is marked manual and is never replaced by the
// address an Agent reports. Clearing it drops the mark too, so the next
// heartbeat fills the address again.
func (r *Repository) UpdateSettings(ctx context.Context, id string, input SettingsInput) error {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 120 ||
		(input.PublicIP != nil && *input.PublicIP != "" && net.ParseIP(*input.PublicIP) == nil) ||
		(input.PublicIPSelected != nil && *input.PublicIPSelected != "" && net.ParseIP(*input.PublicIPSelected) == nil) ||
		(input.ConnectHost != nil && !validConnectHost(strings.TrimSpace(*input.ConnectHost))) {
		return ErrSettings
	}
	tx, err := r.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var allow, maintenance, wasEnabled, manual bool
	var publicIP, connectHost, deleted, selected, candidatesJSON, capabilitiesJSON string
	var outboundMode, outboundListJSON, hostMode, hostListJSON string
	var network storedNetwork
	if err := tx.QueryRowContext(ctx, "SELECT allow_subscription,maintenance,public_ip,public_ip_manual,connect_host,enabled,outbound_source_ip,outbound_interface,host_source_ipv4,host_source_ipv6,outbound_source_mode,outbound_source_list_json,host_source_mode,host_source_list_json,coalesce(deleted_at,''),public_ip_selected,public_addresses_json,capabilities_json FROM nodes WHERE id=?", id).Scan(&allow, &maintenance, &publicIP, &manual, &connectHost, &wasEnabled, &network.OutboundSourceIP, &network.OutboundInterface, &network.HostSourceIPv4, &network.HostSourceIPv6, &outboundMode, &outboundListJSON, &hostMode, &hostListJSON, &deleted, &selected, &candidatesJSON, &capabilitiesJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	// A deleted node cannot be enabled, renamed or pointed at another address.
	if deleted != "" {
		return ErrNodeDeleted
	}
	network.OutboundSourceMode = dbToEgressMode(outboundMode)
	if network.OutboundSourceList, err = decodeStoredEgressList(outboundListJSON); err != nil {
		return err
	}
	network.HostSourceMode = dbToEgressMode(hostMode)
	if network.HostSourceList, err = decodeStoredEgressList(hostListJSON); err != nil {
		return err
	}
	if input.AllowSubscription != nil {
		allow = *input.AllowSubscription
	}
	if input.Maintenance != nil {
		maintenance = *input.Maintenance
	}

	var candidates []PublicAddress
	if candidatesJSON != "" {
		_ = json.Unmarshal([]byte(candidatesJSON), &candidates)
	}

	if input.PublicIPSelected != nil {
		target := strings.TrimSpace(*input.PublicIPSelected)
		if target == "" {
			selected = ""
			manual = false
			publicIP = effectivePublicIP("", candidates)
		} else {
			matched := (target == publicIP)
			if !matched {
				for _, c := range candidates {
					if c.Address == target {
						matched = true
						break
					}
				}
			}
			if !matched {
				return ErrSettings
			}
			selected = target
			publicIP = target
			manual = false
		}
	} else if input.PublicIP != nil {
		target := strings.TrimSpace(*input.PublicIP)
		publicIP = target
		manual = target != ""
		selected = target
	}

	if input.ConnectHost != nil {
		connectHost = strings.TrimSpace(*input.ConnectHost)
	}
	if network, err = networkSettings(network, input); err != nil {
		return err
	}
	if network.OutboundSourceMode != desiredstate.EgressModeAll && len(network.OutboundSourceList.ServiceIDs) > 0 {
		if err := validateEnabledServiceSetsTx(ctx, tx, network.OutboundSourceList.ServiceIDs); err != nil {
			return err
		}
	}
	if network.OutboundSourceMode != desiredstate.EgressModeAll || network.HostSourceMode != desiredstate.EgressModeAll {
		caps := &pb.Capabilities{}
		if capabilitiesJSON != "" {
			if err := storedJSON.Unmarshal([]byte(capabilitiesJSON), caps); err != nil {
				return err
			}
		}
		if err := requireEgressListSupport(&desiredstate.Network{
			OutboundSourceMode: network.OutboundSourceMode,
			HostSourceMode:     network.HostSourceMode,
		}, caps, input.Name); err != nil {
			return err
		}
	}
	outboundListEncoded, err := encodeStoredEgressList(network.OutboundSourceMode, network.OutboundSourceList)
	if err != nil {
		return err
	}
	hostListEncoded, err := encodeStoredEgressList(network.HostSourceMode, network.HostSourceList)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE nodes SET name=?,enabled=?,allow_subscription=?,maintenance=?,public_ip=?,public_ip_manual=?,public_ip_selected=?,connect_host=?,outbound_source_ip=?,outbound_interface=?,host_source_ipv4=?,host_source_ipv6=?,outbound_source_mode=?,outbound_source_list_json=?,host_source_mode=?,host_source_list_json=?,status=CASE WHEN ?=0 THEN 'disabled' WHEN enabled=0 THEN 'offline' ELSE status END WHERE id=?", input.Name, input.Enabled, allow, maintenance, publicIP, manual, selected, connectHost, network.OutboundSourceIP, network.OutboundInterface, network.HostSourceIPv4, network.HostSourceIPv6, egressModeToDB(network.OutboundSourceMode), outboundListEncoded, egressModeToDB(network.HostSourceMode), hostListEncoded, input.Enabled, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if !input.Enabled {
		r.invalidateIdentity(id)
	}
	return nil
}
