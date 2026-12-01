// Package hostnet implements the node side of the server-wide enforced source:
// the single nftables table that rewrites the source address of every new
// outbound connection leaving the interface that owns a configured address.
//
// The Agent never gains CAP_NET_ADMIN and never executes anything but this one
// fixed program. The packaged service runs
// `proxy-agent --apply-host-network <dir>`: on systemd the oneshot unit together
// with the path unit that triggers it, on OpenRC the proxy-agent-host-network
// watcher service (busybox inotifyd) that runs it once at start and again
// whenever desired.json changes. It reads one validated desired file from that
// directory, runs `nft -f -` with the rendered rules on stdin and writes one
// status file back. No shell is involved and the argument list of the one
// program is fixed.
package hostnet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"proxycontrol/internal/platform/vault"
	"proxycontrol/pkg/contracts/desiredstate"
)

// Table is the one nftables table this feature owns. Nothing else on the host is
// read or changed, so deleting the table restores the previous behaviour.
const Table = "proxy_agent_source"

// HopTable is the second table this helper owns: the Hysteria2 port-hop
// redirections (v1.5.0 section 7). It is independent of the source table, and
// deleting it restores the host to a node with no port hopping.
const HopTable = "proxy_agent_hop"

// MaxPortHops bounds one desired file so a single nft invocation stays small.
const MaxPortHops = 32

// FeatureExtraExempt declares support for additional source exemptions.
const FeatureExtraExempt = "extra_exempt"

// FeaturePanelExempt declares support for panel_ipv4/panel_ipv6: connections to
// the panel keep the host's own source, so the Agent stays reachable when an
// enforced address disappears.
const FeaturePanelExempt = "panel_exempt"

// FeatureForcedEgress recognizes the dedicated socket mark used by managed
// egress. The exact mark belongs to QUI; unmarked sockets keep existing rules.
const FeatureForcedEgress = "forced_egress_mark"
const ForcedEgressMark = 0x51554901

// FeatureHostList declares support for host destination sets (host_list_mode,
// host_list_ipv4, host_list_ipv6) and the node-list socket mark exemption
// (list_egress_mark).
const FeatureHostList = "host_list"

// ListEgressMark is the dedicated socket mark set by proxy cores on direct
// connections selected by the node egress list; the host source table returns
// immediately for this mark so those connections keep the core's chosen source.
const ListEgressMark = 0x51554902

// MaxHostListElements bounds the destination list elements per address family.
const MaxHostListElements = 8192

// MaxPanelAddresses bounds the panel destinations per family.
const MaxPanelAddresses = 16

// helperFeatures is what this helper version reports in every status.
func helperFeatures() []string {
	return []string{FeatureExtraExempt, FeaturePanelExempt, FeatureForcedEgress, FeatureHostList}
}

// The helper protocol is two files in one directory. Their names and the field
// set are fixed and minimal: an Agent that has updated itself writes
// DesiredFileName and waits for StatusFileName, while the unit that answers may
// still run the binary installed before that update. A new field may therefore
// only be sent when supported: extra_exempt_ipv4 and extra_exempt_ipv6 appear
// only when needed. Old helpers decode strictly and reject them, so the Agent
// writes them only after the helper receipt declares extra_exempt. panel_ipv4
// and panel_ipv6 follow the same rule with panel_exempt, forced_egress with
// forced_egress_mark, and host_list_mode, host_list_ipv4, host_list_ipv6, and
// list_egress_mark with host_list.
const (
	DesiredFileName = "desired.json"
	StatusFileName  = "status.json"
)

// Desired is the helper input: the addresses the whole server must use and the
// address of the node's own core outbound (A), which must not be rewritten.
type Desired struct {
	ForcedEgress    bool      `json:"forced_egress,omitempty"`
	ExtraExemptIPv4 []string  `json:"extra_exempt_ipv4,omitempty"`
	ExtraExemptIPv6 []string  `json:"extra_exempt_ipv6,omitempty"`
	ID              string    `json:"id"`
	IPv4            string    `json:"ipv4"`
	IPv6            string    `json:"ipv6"`
	ExemptIPv4      string    `json:"exempt_ipv4"`
	ExemptIPv6      string    `json:"exempt_ipv6"`
	PortHops        []PortHop `json:"port_hops,omitempty"`
	// PanelIPv4 and PanelIPv6 are the panel control destinations that are never
	// rewritten. Written only after the helper receipt declares panel_exempt.
	PanelIPv4 []string `json:"panel_ipv4,omitempty"`
	PanelIPv6 []string `json:"panel_ipv6,omitempty"`
	// HostListMode, HostListIPv4, HostListIPv6 and ListEgressMark are written
	// only after the helper receipt declares host_list.
	HostListMode   string   `json:"host_list_mode,omitempty"`
	HostListIPv4   []string `json:"host_list_ipv4,omitempty"`
	HostListIPv6   []string `json:"host_list_ipv6,omitempty"`
	ListEgressMark bool     `json:"list_egress_mark,omitempty"`
}

// PortHop is one Hysteria2 inbound's UDP range redirected to its listener.
type PortHop struct {
	Start  int `json:"start"`
	End    int `json:"end"`
	Target int `json:"target"`
}

// Status is the helper outcome for one Desired.ID.
type Status struct {
	Features []string `json:"features,omitempty"`
	ID       string   `json:"id"`
	OK       bool     `json:"ok"`
	Error    string   `json:"error,omitempty"`
}

// Validate re-checks the desired state with the shared contract validator. The
// helper is a separate process started by the packaged service (the systemd
// oneshot/path units or the OpenRC watcher) and does not trust its input.
func (d Desired) Validate() error {
	if d.ID == "" {
		return errors.New("missing id")
	}
	if err := (desiredstate.Network{HostSourceIPv4: d.IPv4, HostSourceIPv6: d.IPv6}).Validate(); err != nil {
		return err
	}
	if d.ForcedEgress && d.IPv4 == "" && d.IPv6 == "" {
		return errors.New("managed egress marking requires an enforced source address")
	}
	if d.ListEgressMark && d.IPv4 == "" && d.IPv6 == "" {
		return errors.New("list egress mark exemption requires an enforced source address")
	}
	if d.ExemptIPv4 != "" {
		if err := (desiredstate.Network{HostSourceIPv4: d.ExemptIPv4}).Validate(); err != nil {
			return fmt.Errorf("invalid exempt IPv4: %w", err)
		}
	}
	if d.ExemptIPv6 != "" {
		if err := (desiredstate.Network{HostSourceIPv6: d.ExemptIPv6}).Validate(); err != nil {
			return fmt.Errorf("invalid exempt IPv6: %w", err)
		}
	}
	if len(d.ExtraExemptIPv4) > 16 || len(d.ExtraExemptIPv6) > 16 {
		return errors.New("too many extra exempt addresses (maximum 16 per family)")
	}
	for i, address := range d.ExtraExemptIPv4 {
		if address == "" {
			return fmt.Errorf("empty extra exempt IPv4 at index %d", i)
		}
		if err := (desiredstate.Network{HostSourceIPv4: address}).Validate(); err != nil {
			return fmt.Errorf("invalid extra exempt IPv4 at index %d: %w", i, err)
		}
	}
	for i, address := range d.ExtraExemptIPv6 {
		if address == "" {
			return fmt.Errorf("empty extra exempt IPv6 at index %d", i)
		}
		if err := (desiredstate.Network{HostSourceIPv6: address}).Validate(); err != nil {
			return fmt.Errorf("invalid extra exempt IPv6 at index %d: %w", i, err)
		}
	}
	if err := validPanelAddresses(d.PanelIPv4, 4); err != nil {
		return err
	}
	if err := validPanelAddresses(d.PanelIPv6, 6); err != nil {
		return err
	}
	switch d.HostListMode {
	case desiredstate.EgressModeAll:
		if len(d.HostListIPv4) > 0 || len(d.HostListIPv6) > 0 {
			return errors.New("host list entries require a host list mode")
		}
	case desiredstate.EgressModeOnlyListed, desiredstate.EgressModeExceptListed:
		if d.IPv4 == "" && d.IPv6 == "" {
			return errors.New("host list mode requires an enforced source address")
		}
		if len(d.HostListIPv4) > 0 && d.IPv4 == "" {
			return errors.New("host list IPv4 entries require an enforced IPv4 address")
		}
		if len(d.HostListIPv6) > 0 && d.IPv6 == "" {
			return errors.New("host list IPv6 entries require an enforced IPv6 address")
		}
		if _, err := normalizeHostList(d.HostListIPv4, 4); err != nil {
			return err
		}
		if _, err := normalizeHostList(d.HostListIPv6, 6); err != nil {
			return err
		}
	default:
		return fmt.Errorf("invalid host list mode %q", d.HostListMode)
	}
	if len(d.PortHops) > MaxPortHops {
		return errors.New("too many port hops")
	}
	for i, hop := range d.PortHops {
		if hop.Start < 1 || hop.Start > 65535 || hop.End < 1 || hop.End > 65535 || hop.End <= hop.Start {
			return errors.New("invalid hop port range")
		}
		if hop.Target < 1 || hop.Target > 65535 {
			return errors.New("invalid hop target port")
		}
		for _, other := range d.PortHops[:i] {
			if hop.Start <= other.End && other.Start <= hop.End {
				return errors.New("hop port ranges overlap")
			}
		}
	}
	return nil
}

// validPanelAddresses checks one family's panel destinations: unicast literals
// of that family, at most MaxPanelAddresses.
func validPanelAddresses(addresses []string, family int) error {
	if len(addresses) > MaxPanelAddresses {
		return fmt.Errorf("too many panel IPv%d addresses (maximum %d)", family, MaxPanelAddresses)
	}
	for i, value := range addresses {
		address, err := netip.ParseAddr(value)
		if err != nil || address.Zone() != "" || address.IsUnspecified() || address.IsMulticast() || address.Unmap().Is4() != (family == 4) {
			return fmt.Errorf("invalid panel IPv%d address at index %d", family, i)
		}
	}
	return nil
}

// normalizeHostList validates one family's destination list entries and returns
// the sorted, deduplicated canonical nftables strings.
func normalizeHostList(entries []string, family int) ([]string, error) {
	if len(entries) > MaxHostListElements {
		return nil, fmt.Errorf("too many host list IPv%d entries (maximum %d)", family, MaxHostListElements)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(entries))
	list := make([]string, 0, len(entries))
	for i, value := range entries {
		canonical, err := parseHostListElement(value, family)
		if err != nil {
			return nil, fmt.Errorf("invalid host list IPv%d entry at index %d: %w", family, i, err)
		}
		if !seen[canonical] {
			seen[canonical] = true
			list = append(list, canonical)
		}
	}
	sort.Strings(list)
	return list, nil
}

// parseHostListElement parses one IP or CIDR entry for family (4 or 6) without
// a zone and returns its canonical form (masked CIDR or unmapped IP).
func parseHostListElement(value string, family int) (string, error) {
	if prefix, err := netip.ParsePrefix(value); err == nil {
		addr := prefix.Addr()
		if addr.Is4In6() || addr.Is4() != (family == 4) {
			return "", fmt.Errorf("address family mismatch for IPv%d", family)
		}
		return prefix.Masked().String(), nil
	}
	address, err := netip.ParseAddr(value)
	if err != nil || address.Zone() != "" || address.Unmap().Is4() != (family == 4) {
		return "", fmt.Errorf("invalid IPv%d address or CIDR", family)
	}
	return address.Unmap().String(), nil
}

// Clear reports whether no family is configured: the table is then removed
// instead of being rewritten, and an unconfigured family is never translated.
func (d Desired) Clear() bool { return d.IPv4 == "" && d.IPv6 == "" && len(d.PortHops) == 0 }

// InterfaceLookup resolves the interface that owns an address. An address that
// is not assigned locally is an error: the rule would never match.
type InterfaceLookup func(address string) (string, error)

// HostInterfaceLookup is the production lookup: it inspects the local
// interfaces.
func HostInterfaceLookup(address string) (string, error) {
	target := net.ParseIP(address)
	if target == nil {
		return "", fmt.Errorf("address %s does not parse", address)
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, entry := range interfaces {
		assigned, err := entry.Addrs()
		if err != nil {
			return "", err
		}
		for _, value := range assigned {
			ip, _, err := net.ParseCIDR(value.String())
			if err != nil {
				return "", err
			}
			if ip.Equal(target) {
				return entry.Name, nil
			}
		}
	}
	return "", fmt.Errorf("address %s is not assigned to any local interface", address)
}

// Render returns the rule file of one desired state. Each of the two tables this
// helper owns is created before it is deleted, so a first install works and a
// clear request removes a table that was in force before. The Hysteria2 hop
// table is appended after the source table; neither rewrites the other.
func Render(desired Desired, interfaces InterfaceLookup) ([]byte, error) {
	if err := desired.Validate(); err != nil {
		return nil, err
	}
	ipv4, ipv6 := canonicalAddress(desired.IPv4), canonicalAddress(desired.IPv6)
	exemptIPv4, exemptIPv6 := canonicalAddress(desired.ExemptIPv4), canonicalAddress(desired.ExemptIPv6)
	var rules strings.Builder
	rules.WriteString("table inet " + Table + " {} # makes the delete safe on first install\n")
	rules.WriteString("delete table inet " + Table + "\n")
	if ipv4 != "" || ipv6 != "" {
		if interfaces == nil {
			return nil, errors.New("no interface lookup")
		}
		rules.WriteString("table inet " + Table + " {\n")
		if desired.HostListMode != "" {
			if ipv4 != "" {
				elements, err := normalizeHostList(desired.HostListIPv4, 4)
				if err != nil {
					return nil, err
				}
				writeHostListSet(&rules, "host_list4", "ipv4_addr", elements)
			}
			if ipv6 != "" {
				elements, err := normalizeHostList(desired.HostListIPv6, 6)
				if err != nil {
					return nil, err
				}
				writeHostListSet(&rules, "host_list6", "ipv6_addr", elements)
			}
		}
		rules.WriteString("  chain postrouting {\n")
		rules.WriteString("    type nat hook postrouting priority 90; # before Docker/other srcnat chains (100); first NAT binding wins\n")
		if desired.ListEgressMark {
			fmt.Fprintf(&rules, "    meta mark 0x%x return\n", ListEgressMark)
		}
		// A marked dial must not escape through an exemption just because
		// the kernel initially picked an exempt address. Leave loopback
		// alone and select each forced source by the packet's own family.
		if desired.ForcedEgress {
			if ipv4 != "" {
				fmt.Fprintf(&rules, "    oifname != \"lo\" meta nfproto ipv4 meta mark 0x%x%s snat ip to %s\n", ForcedEgressMark, hostListMatch("ip", "host_list4", desired.HostListMode), ipv4)
			}
			if ipv6 != "" {
				fmt.Fprintf(&rules, "    oifname != \"lo\" meta nfproto ipv6 meta mark 0x%x%s snat ip6 to %s\n", ForcedEgressMark, hostListMatch("ip6", "host_list6", desired.HostListMode), ipv6)
			}
		}
		if ipv4 != "" {
			name, err := interfaces(ipv4)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&rules, "    oifname %q ip saddr != { %s }%s%s snat ip to %s\n", name, sourceSet(ipv4, exemptIPv4, desired.ExtraExemptIPv4...), panelMatch("ip", desired.PanelIPv4), hostListMatch("ip", "host_list4", desired.HostListMode), ipv4)
		}
		if ipv6 != "" {
			name, err := interfaces(ipv6)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&rules, "    oifname %q ip6 saddr != { %s }%s%s snat ip6 to %s\n", name, sourceSet(ipv6, exemptIPv6, desired.ExtraExemptIPv6...), panelMatch("ip6", desired.PanelIPv6), hostListMatch("ip6", "host_list6", desired.HostListMode), ipv6)
		}
		rules.WriteString("  }\n")
		rules.WriteString("}\n")
	}
	rules.WriteString("table inet " + HopTable + " {} # makes the delete safe on first install\n")
	rules.WriteString("delete table inet " + HopTable + "\n")
	if len(desired.PortHops) > 0 {
		hops := append([]PortHop(nil), desired.PortHops...)
		sort.Slice(hops, func(i, j int) bool { return hops[i].Start < hops[j].Start })
		rules.WriteString("table inet " + HopTable + " {\n")
		rules.WriteString("  chain prerouting {\n")
		rules.WriteString("    type nat hook prerouting priority dstnat; policy accept;\n")
		for _, hop := range hops {
			fmt.Fprintf(&rules, "    udp dport %d-%d redirect to :%d\n", hop.Start, hop.End, hop.Target)
		}
		rules.WriteString("  }\n")
		rules.WriteString("}\n")
	}
	return []byte(rules.String()), nil
}

// writeHostListSet writes one family's named interval set before the chain.
func writeHostListSet(rules *strings.Builder, name, addrType string, elements []string) {
	fmt.Fprintf(rules, "  set %s {\n", name)
	fmt.Fprintf(rules, "    type %s; flags interval; auto-merge;\n", addrType)
	if len(elements) > 0 {
		fmt.Fprintf(rules, "    elements = { %s }\n", strings.Join(elements, ", "))
	}
	rules.WriteString("  }\n")
}

// hostListMatch is the destination set condition appended before snat when a
// host list mode is active, or empty in all-traffic mode.
func hostListMatch(family, setName, mode string) string {
	switch mode {
	case desiredstate.EgressModeOnlyListed:
		return fmt.Sprintf(" %s daddr @%s", family, setName)
	case desiredstate.EgressModeExceptListed:
		return fmt.Sprintf(" %s daddr != @%s", family, setName)
	default:
		return ""
	}
}

// panelMatch is the destination condition that leaves connections to the panel
// untranslated, or nothing when no panel address of the family is known.
func panelMatch(family string, addresses []string) string {
	seen := map[string]bool{}
	var list []string
	for _, value := range addresses {
		if address := canonicalAddress(value); address != "" && !seen[address] {
			seen[address] = true
			list = append(list, address)
		}
	}
	if len(list) == 0 {
		return ""
	}
	return fmt.Sprintf(" %s daddr != { %s }", family, strings.Join(list, ", "))
}

// canonicalAddress renders one configured address the way the core renderer does,
// so a mapped IPv4 address and its plain form produce the same rule and nft only
// ever sees an address of the family the rule belongs to. Validate has already
// accepted the value when this runs.
func canonicalAddress(value string) string {
	if value == "" {
		return ""
	}
	address, err := netip.ParseAddr(value)
	if err != nil {
		return value
	}
	return address.Unmap().String()
}

// sourceSet is the set of sources a family keeps. The exemption is the node's
// core outbound address, so A wins for the traffic the core itself sends; the
// caller only sets it for its own family. An exemption equal to the source is
// omitted, so the rule never carries the same address twice.
func sourceSet(source, exempt string, extra ...string) string {
	addresses := []string{source}
	seen := map[string]bool{source: true}
	for _, value := range append([]string{exempt}, extra...) {
		address := canonicalAddress(value)
		if address != "" && !seen[address] {
			addresses = append(addresses, address)
			seen[address] = true
		}
	}
	return strings.Join(addresses, ", ")
}

// NftRun hands a rendered rule file to nft. It is injectable so the tests can
// assert the exact rules without an nftables host.
type NftRun func(ctx context.Context, rules []byte) error

// nftPaths are the fixed locations nft is looked up in, in order. The
// environment's PATH is never consulted: the helper executes exactly one known
// program and must not run whatever a modified environment points at.
var nftPaths = []string{"/usr/sbin/nft", "/sbin/nft", "/usr/bin/nft"}

// RunNft applies the rules with the first nft found in nftPaths, with a fixed
// argument list and the rules on stdin.
func RunNft(ctx context.Context, rules []byte) error {
	for _, path := range nftPaths {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Mode()&0111 == 0 {
			continue
		}
		command := exec.CommandContext(ctx, path, "-f", "-")
		command.Stdin = bytes.NewReader(rules)
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("nft -f - failed: %w: %s", err, strings.TrimSpace(string(output)))
		}
		return nil
	}
	return fmt.Errorf("nft was not found in %s", strings.Join(nftPaths, ", "))
}

// Apply renders and applies one desired state. It is the helper's whole job.
func Apply(ctx context.Context, desired Desired, interfaces InterfaceLookup, run NftRun) error {
	rules, err := Render(desired, interfaces)
	if err != nil {
		return err
	}
	return run(ctx, rules)
}

// applyDesired is the render-and-apply step of the helper entry point. It is a
// variable so the tests can drive the file protocol without an nftables host.
var applyDesired = func(ctx context.Context, desired Desired) error {
	return Apply(ctx, desired, HostInterfaceLookup, RunNft)
}

// RunHelper is the --apply-host-network entry point. Before the first publish,
// it advertises its features without applying any network rules.
func RunHelper(ctx context.Context, directory string) error {
	desired, err := ReadDesired(directory)
	if errors.Is(err, fs.ErrNotExist) {
		return WriteStatus(directory, Status{OK: true, Features: helperFeatures()})
	}
	if err != nil {
		return err
	}
	applyErr := applyDesired(ctx, desired)
	status := Status{ID: desired.ID, OK: applyErr == nil, Features: helperFeatures()}
	if applyErr != nil {
		status.Error = applyErr.Error()
	}
	if err := WriteStatus(directory, status); err != nil {
		return errors.Join(applyErr, err)
	}
	return applyErr
}

// HelperInstalled reports whether the host-network helper units are present.
// The same fixed program maintains both tables, so an Agent only advertises
// port hopping when the helper that would create the hop table can run.
func HelperInstalled() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	for _, paths := range [][]string{
		{"/etc/systemd/system/proxy-agent-host-network.service", "/etc/systemd/system/proxy-agent-host-network.path"},
		{"/etc/init.d/proxy-agent-host-network", "/usr/local/lib/proxy-agent/host-network-watch"},
	} {
		good := true
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				good = false
			}
		}
		if good {
			return true
		}
	}
	return false
}

// ReadDesired reads and validates the helper input of one directory. Decoding is
// strict: an unknown field means the file was written by a newer Agent and
// applying it would silently drop a setting.
func ReadDesired(directory string) (Desired, error) {
	data, err := os.ReadFile(filepath.Join(directory, DesiredFileName))
	if err != nil {
		return Desired{}, err
	}
	var desired Desired
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&desired); err != nil {
		return Desired{}, fmt.Errorf("invalid %s: %w", DesiredFileName, err)
	}
	return desired, desired.Validate()
}

// WriteDesired publishes one desired state atomically, so the helper never reads
// a half-written file.
func WriteDesired(directory string, desired Desired) error {
	data, err := json.Marshal(desired)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(directory, DesiredFileName), append(data, '\n'))
}

// ReadStatus reads the last helper outcome. Unknown fields are tolerated: a
// newer helper must not break the Agent that is waiting for it.
func ReadStatus(directory string) (Status, error) {
	data, err := os.ReadFile(filepath.Join(directory, StatusFileName))
	if err != nil {
		return Status{}, err
	}
	var status Status
	if err := json.Unmarshal(data, &status); err != nil {
		return Status{}, fmt.Errorf("invalid %s: %w", StatusFileName, err)
	}
	return status, nil
}

// WriteStatus publishes one outcome atomically. The temporary file is hidden, so
// it is neither watched by the systemd path unit nor mistaken for a result.
func WriteStatus(directory string, status Status) error {
	data, err := json.Marshal(status)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(directory, StatusFileName), append(data, '\n'))
}

// writeAtomic replaces path in one rename after flushing the new content.
func writeAtomic(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if err := file.Chmod(0600); err != nil {
		file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	return vault.SyncDir(filepath.Dir(path))
}
