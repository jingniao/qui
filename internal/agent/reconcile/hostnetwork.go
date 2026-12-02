package reconcile

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"sort"
	"time"

	"proxycontrol/internal/agent/hostlist"
	"proxycontrol/internal/agent/hostnet"
	"proxycontrol/pkg/contracts/desiredstate"
)

// hostNetworkFailedCode is the temporary apply failure code of a node whose
// server-wide enforced source could not be applied or could not prove that the
// panel is still reachable. It is never cached: the helper can be installed or
// started later, so the same revision is retried.
const hostNetworkFailedCode = "host_network_failed"

var hostNetworkCheckMark = hostnet.CheckForcedEgressMark

const (
	// hostNetworkTimeout bounds the whole helper interaction. It is deliberately
	// independent of the apply context: the helper must reach the state of the
	// revision that is about to be committed even when the apply that triggered
	// it ran out of time.
	hostNetworkTimeout = 15 * time.Second
	// hostNetworkDialTimeout bounds one reachability dial.
	hostNetworkDialTimeout = 5 * time.Second
	// hostNetworkPollInterval is how often the helper status file is re-read.
	hostNetworkPollInterval = 100 * time.Millisecond
)

// appliedHostList records the server destination list elements last confirmed
// by the host-network helper, protected by Reconciler.hostNetworkMu.
type appliedHostList struct {
	valid bool
	mode  string
	ipv4  []string
	ipv6  []string
}

// hostNetworkStatusWait bounds how long the Agent waits for the helper to report
// the outcome of one desired file. It is a variable so the tests do not sleep for
// the production ten seconds.
var hostNetworkStatusWait = 10 * time.Second

// hostNetworkSupported reports whether this host can enforce the source. It is a
// variable so the tests can drive the Linux path on a development host that has
// no nftables.
var hostNetworkSupported = func() bool { return runtime.GOOS == "linux" }

// hostNetworkDial proves that a new connection of one family still reaches the
// panel. It is a variable so the tests can fail or stall the proof.
var hostNetworkDial = func(ctx context.Context, network, address string) error {
	dialCtx, cancel := context.WithTimeout(ctx, hostNetworkDialTimeout)
	defer cancel()
	var dialer net.Dialer
	connection, err := dialer.DialContext(dialCtx, network, address)
	if err != nil {
		return err
	}
	return connection.Close()
}

// hostNetworkDialFrom proves that a connection sent from one local source still
// reaches the panel. It is a variable so the tests can fail or stall the proof.
var hostNetworkDialFrom = func(ctx context.Context, network, source, address string) error {
	dialCtx, cancel := context.WithTimeout(ctx, hostNetworkDialTimeout)
	defer cancel()
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(source)}}
	connection, err := dialer.DialContext(dialCtx, network, address)
	if err != nil {
		return err
	}
	return connection.Close()
}

// applyHostNetwork mirrors one revision in the helper. A nil network is the empty
// network: the revision configures nothing, so the table is removed.
func (r *Reconciler) applyHostNetwork(ctx context.Context, state desiredstate.State) error {
	r.HostNetworkPortHops = collectPortHops(state.Inbounds)
	value := desiredstate.Network{}
	if state.Network != nil {
		value = *state.Network
	}
	sync := r.HostNetworkSync
	if sync == nil {
		return r.syncHostNetworkState(ctx, state)
	}
	return sync(ctx, value)
}

// restoreCurrentHostNetwork undoes an early host-network update without
// disturbing the previous core, which may still be serving the old revision.
func (r *Reconciler) restoreCurrentHostNetwork(ctx context.Context) error {
	var state desiredstate.State
	if r.manifest.Revision > 0 {
		data, err := r.readRevision(r.manifest.Revision)
		if err != nil {
			return err
		}
		state, err = desiredstate.Decode(data)
		if err != nil {
			return err
		}
	}
	return r.applyHostNetwork(ctx, state)
}

// collectPortHops mirrors the enabled Hysteria2 hop inbounds of one revision
// into the helper's second table. A hop range has no listener of its own: the
// target is the inbound's real listening port.
func collectPortHops(inbounds []desiredstate.Inbound) []hostnet.PortHop {
	var hops []hostnet.PortHop
	for _, in := range inbounds {
		if !in.Enabled || in.Protocol != "hysteria2" {
			continue
		}
		q := in.Settings.QUIC
		if !q.HasHop() {
			continue
		}
		hops = append(hops, hostnet.PortHop{Start: q.HopPortStart, End: q.HopPortEnd, Target: in.Port})
	}
	return hops
}

func (r *Reconciler) syncHostNetworkState(ctx context.Context, state desiredstate.State) error {
	r.hostNetworkMu.Lock()
	defer r.hostNetworkMu.Unlock()
	r.hostNetworkGen++

	var network desiredstate.Network
	if state.Network != nil {
		network = *state.Network
	}
	configured := network.HostSourceIPv4 != "" || network.HostSourceIPv6 != "" || len(r.HostNetworkPortHops) > 0
	directory := r.HostNetworkDirectory
	if directory == "" {
		if !configured {
			r.lastHostListApplied = appliedHostList{}
			return nil
		}
		return errors.New("the host-network helper is not installed")
	}
	if _, err := os.Stat(directory); err != nil {
		if !configured && errors.Is(err, fs.ErrNotExist) {
			// An install that predates the feature has neither the helper nor
			// anything to clear, so it keeps working unchanged.
			r.lastHostListApplied = appliedHostList{}
			return nil
		}
		return fmt.Errorf("the host-network helper directory %s is unavailable: %w", directory, err)
	}
	if !hostNetworkSupported() {
		if !configured {
			r.lastHostListApplied = appliedHostList{}
			return nil
		}
		return errors.New("the server-wide enforced source requires Linux")
	}
	if !configured {
		// Nothing is configured, so the helper is only needed when the
		// retained desired file still enforces a family, or when it is a clear
		// request the helper never confirmed: that request may have been
		// published while the helper was not running, so an earlier table can
		// still be in force. Writing a clear request to a helper that is
		// missing or broken would fail every apply on a node that never used
		// the feature, which is why an absent file stays a no-op.
		retained, err := hostnet.ReadDesired(directory)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			r.lastHostListApplied = appliedHostList{}
			return nil
		case err == nil && retained.Clear():
			status, statusErr := hostnet.ReadStatus(directory)
			if statusErr == nil && status.ID == retained.ID && status.OK {
				r.lastHostListApplied = appliedHostList{}
				return nil
			}
		}
	}
	// A fresh context: the helper must still be driven to the state of the
	// revision that is about to be committed when the apply context is done.
	proofCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostNetworkTimeout)
	defer cancel()
	id, err := hostNetworkID()
	if err != nil {
		return err
	}
	desired, panelExempt, err := r.buildHostNetworkDesired(proofCtx, directory, id, state, r.HostNetworkPortHops)
	if err != nil {
		return err
	}
	r.lastHostListApplied = appliedHostList{}
	if err := hostnet.WriteDesired(directory, desired); err != nil {
		return err
	}
	if err := r.waitHostNetworkStatus(proofCtx, directory, id); err != nil {
		return err
	}
	if network.HostListed() {
		r.lastHostListApplied = appliedHostList{
			valid: true,
			mode:  desired.HostListMode,
			ipv4:  slices.Clone(desired.HostListIPv4),
			ipv6:  slices.Clone(desired.HostListIPv6),
		}
	}
	if !configured {
		return nil
	}
	if r.ControlAddress == "" {
		return errors.New("the panel control address is unknown, so the enforced source cannot be proven")
	}
	for _, family := range hostNetworkFamilies(network) {
		available, err := controlFamilyAvailable(proofCtx, r.ControlAddress, family.family)
		if err != nil {
			return err
		}
		if !available {
			continue
		}
		if panelExempt {
			// The panel is exempt, so an unbound dial no longer passes the
			// translation. Binding the enforced address sends exactly what
			// the translation would, which proves that address still works.
			source := network.HostSourceIPv4
			if family.family == 6 {
				source = network.HostSourceIPv6
			}
			if err := hostNetworkDialFrom(proofCtx, family.network, source, r.ControlAddress); err != nil {
				return fmt.Errorf("new %s connections from the enforced source %s do not reach the panel at %s: %w", family.network, source, r.ControlAddress, err)
			}
			continue
		}
		if err := hostNetworkDial(proofCtx, family.network, r.ControlAddress); err != nil {
			return fmt.Errorf("new %s connections no longer reach the panel at %s: %w", family.network, r.ControlAddress, err)
		}
	}
	return nil
}

// buildHostNetworkDesired constructs the helper Desired file for state using
// the current cached snapshot of server destination list domains (without
// triggering DNS lookups).
func (r *Reconciler) buildHostNetworkDesired(ctx context.Context, directory, id string, state desiredstate.State, portHops []hostnet.PortHop) (hostnet.Desired, bool, error) {
	var network desiredstate.Network
	if state.Network != nil {
		network = *state.Network
	}
	var listV4, listV6 []string
	if network.HostListed() {
		if err := requireHostListFeature(directory); err != nil {
			return hostnet.Desired{}, false, err
		}
		var err error
		listV4, listV6, err = hostListElements(network, r.HostList)
		if err != nil {
			return hostnet.Desired{}, false, err
		}
	}
	return r.buildHostNetworkDesiredWithList(ctx, directory, id, state, portHops, listV4, listV6)
}

func (r *Reconciler) buildHostNetworkDesiredWithList(ctx context.Context, directory, id string, state desiredstate.State, portHops []hostnet.PortHop, listV4, listV6 []string) (hostnet.Desired, bool, error) {
	var network desiredstate.Network
	if state.Network != nil {
		network = *state.Network
	}
	desired := hostnet.Desired{
		ID:         id,
		IPv4:       network.HostSourceIPv4,
		IPv6:       network.HostSourceIPv6,
		ExemptIPv4: exemptAddress(network.OutboundSourceIP, 4),
		ExemptIPv6: exemptAddress(network.OutboundSourceIP, 6),
		PortHops:   portHops,
	}
	if state.NeedsForcedEgress() {
		status, err := hostnet.ReadStatus(directory)
		if err != nil {
			return hostnet.Desired{}, false, fmt.Errorf("read the managed egress host-network helper status: %w", err)
		}
		if !slices.Contains(status.Features, hostnet.FeatureForcedEgress) {
			return hostnet.Desired{}, false, errors.New("the host-network helper lacks managed egress support; update the Agent services")
		}
		if err := hostnet.CheckForcedEgressMark(); err != nil {
			return hostnet.Desired{}, false, err
		}
		desired.ForcedEgress = true
	}
	desired.ExtraExemptIPv4, desired.ExtraExemptIPv6 = desiredstate.ExtraHostExemptions(state)
	for _, family := range hostNetworkFamilies(network) {
		extra := desired.ExtraExemptIPv4
		if family.family == 6 {
			extra = desired.ExtraExemptIPv6
		}
		if len(extra) > 16 {
			return hostnet.Desired{}, false, fmt.Errorf("extra IPv%d exemptions exceed the limit of 16", family.family)
		}
	}
	if len(desired.ExtraExemptIPv4)+len(desired.ExtraExemptIPv6) > 0 {
		status, err := hostnet.ReadStatus(directory)
		if err != nil || !slices.Contains(status.Features, hostnet.FeatureExtraExempt) {
			return hostnet.Desired{}, false, errors.New("the host-network helper is too old for extra exemptions; run qui-update --component agent once on the node")
		}
	}
	if network.HostListed() {
		if err := requireHostListFeature(directory); err != nil {
			return hostnet.Desired{}, false, err
		}
		desired.HostListMode = network.HostSourceMode
		desired.HostListIPv4 = listV4
		desired.HostListIPv6 = listV6
	}
	// A list-bound connection carries its exemption on the socket so that
	// ordinary connections sharing the address still follow the server rule.
	listedInbound := slices.ContainsFunc(state.Inbounds, func(in desiredstate.Inbound) bool {
		return in.Enabled && in.EgressListed()
	})
	if (network.OutboundListed() || listedInbound) && (network.HostSourceIPv4 != "" || network.HostSourceIPv6 != "") {
		if err := requireHostListFeature(directory); err != nil {
			return hostnet.Desired{}, false, err
		}
		if err := hostNetworkCheckMark(); err != nil {
			return hostnet.Desired{}, false, err
		}
		if network.OutboundListed() {
			desired.ExemptIPv4 = ""
			desired.ExemptIPv6 = ""
		}
		desired.ListEgressMark = true
	}
	// A helper that declares panel_exempt leaves connections to the panel
	// untranslated, so a removed or changed enforced address cannot cut the
	// Agent off from the panel that would publish the fix.
	panelExempt := false
	if len(hostNetworkFamilies(network)) > 0 {
		status, err := hostnet.ReadStatus(directory)
		panelExempt = err == nil && slices.Contains(status.Features, hostnet.FeaturePanelExempt)
		if panelExempt {
			if r.ControlAddress == "" {
				return hostnet.Desired{}, false, errors.New("the panel control address is unknown, so it cannot be kept out of the enforced source")
			}
			desired.PanelIPv4, desired.PanelIPv6, err = controlAddresses(ctx, r.ControlAddress)
			if err != nil {
				return hostnet.Desired{}, false, err
			}
		}
	}
	return desired, panelExempt, nil
}

func requireHostListFeature(directory string) error {
	status, err := hostnet.ReadStatus(directory)
	if err != nil || !slices.Contains(status.Features, hostnet.FeatureHostList) {
		return errors.New("the host-network helper lacks destination list support; run qui-update --component agent")
	}
	return nil
}

// hostListElements merges static CIDR/IP entries and currently cached domain
// resolutions into sorted, deduplicated IPv4 and IPv6 lists.
func hostListElements(network desiredstate.Network, resolver *hostlist.Resolver) ([]string, []string, error) {
	if resolver == nil {
		return nil, nil, errors.New("host destination list resolver is not configured")
	}
	if network.HostSourceList == nil {
		return nil, nil, nil
	}
	seenV4 := map[string]bool{}
	seenV6 := map[string]bool{}
	for _, entry := range network.HostSourceList.CIDRs {
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			addr := prefix.Addr()
			if addr.Is4In6() {
				return nil, nil, fmt.Errorf("invalid host list CIDR %q", entry)
			}
			canonical := prefix.Masked().String()
			if addr.Is4() {
				seenV4[canonical] = true
			} else {
				seenV6[canonical] = true
			}
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil && addr.Zone() == "" {
			addr = addr.Unmap()
			if addr.Is4() {
				seenV4[addr.String()] = true
			} else {
				seenV6[addr.String()] = true
			}
			continue
		}
		return nil, nil, fmt.Errorf("invalid host list entry %q", entry)
	}
	snapV4, snapV6, _, _ := resolver.Snapshot(network.HostSourceList.Domains)
	for _, ip := range snapV4 {
		seenV4[ip] = true
	}
	for _, ip := range snapV6 {
		seenV6[ip] = true
	}
	// The server destination list is shared across IPv4 and IPv6 and applies
	// only to families that configure an enforced host source (design section
	// 5.2). Helper validation rejects entries for an unconfigured family, so
	// entries of an unconfigured family are omitted.
	var v4, v6 []string
	if network.HostSourceIPv4 != "" && len(seenV4) > 0 {
		v4 = make([]string, 0, len(seenV4))
		for entry := range seenV4 {
			v4 = append(v4, entry)
		}
		sort.Strings(v4)
		if len(v4) > hostnet.MaxHostListElements {
			return nil, nil, fmt.Errorf("host list IPv4 entries (%d) exceed the limit of %d", len(v4), hostnet.MaxHostListElements)
		}
	}
	if network.HostSourceIPv6 != "" && len(seenV6) > 0 {
		v6 = make([]string, 0, len(seenV6))
		for entry := range seenV6 {
			v6 = append(v6, entry)
		}
		sort.Strings(v6)
		if len(v6) > hostnet.MaxHostListElements {
			return nil, nil, fmt.Errorf("host list IPv6 entries (%d) exceed the limit of %d", len(v6), hostnet.MaxHostListElements)
		}
	}
	return v4, v6, nil
}

func hasHostListDomains(state desiredstate.State) bool {
	return state.Network != nil &&
		state.Network.HostListed() &&
		state.Network.HostSourceList != nil &&
		len(state.Network.HostSourceList.Domains) > 0
}

func (r *Reconciler) readRevisionStateLocked(revision int64) (desiredstate.State, error) {
	data, err := r.readRevision(revision)
	if err != nil {
		return desiredstate.State{}, fmt.Errorf("read revision %d: %w", revision, err)
	}
	state, err := desiredstate.Decode(data)
	if err != nil {
		return desiredstate.State{}, fmt.Errorf("decode revision %d: %w", revision, err)
	}
	return state, nil
}

// RefreshHostList re-resolves the running revision's server destination list
// domains and rewrites desired.json only when the effective address sets
// changed. It skips panel reachability checks because panel exemptions precede
// destination list rules in the nftables chain.
func (r *Reconciler) RefreshHostList(ctx context.Context) error {
	r.mu.Lock()
	revision := r.manifest.Revision
	var state desiredstate.State
	var err error
	if revision > 0 {
		state, err = r.readRevisionStateLocked(revision)
	}
	r.hostNetworkMu.Lock()
	gen := r.hostNetworkGen
	r.hostNetworkMu.Unlock()
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if revision == 0 || !hasHostListDomains(state) {
		return nil
	}
	if r.HostList == nil {
		return errors.New("host destination list resolver is not configured")
	}
	domains := slices.Clone(state.Network.HostSourceList.Domains)
	if err := r.HostList.Refresh(ctx, domains); err != nil {
		return err
	}
	r.hostNetworkMu.Lock()
	defer r.hostNetworkMu.Unlock()
	if r.hostNetworkGen != gen {
		// A publish, restore, or rollback synced the helper while DNS was
		// resolving; leave its newer state intact.
		return nil
	}
	directory := r.HostNetworkDirectory
	if directory == "" {
		return errors.New("the host-network helper is not installed")
	}
	if !hostNetworkSupported() {
		return errors.New("the server-wide enforced source requires Linux")
	}
	network := *state.Network
	listV4, listV6, err := hostListElements(network, r.HostList)
	if err != nil {
		return err
	}
	if r.lastHostListApplied.valid &&
		r.lastHostListApplied.mode == network.HostSourceMode &&
		slices.Equal(r.lastHostListApplied.ipv4, listV4) &&
		slices.Equal(r.lastHostListApplied.ipv6, listV6) {
		return nil
	}
	refreshCtx, cancel := context.WithTimeout(ctx, hostNetworkTimeout)
	defer cancel()
	id, err := hostNetworkID()
	if err != nil {
		return err
	}
	desired, _, err := r.buildHostNetworkDesiredWithList(refreshCtx, directory, id, state, collectPortHops(state.Inbounds), listV4, listV6)
	if err != nil {
		return err
	}
	if err := hostnet.WriteDesired(directory, desired); err != nil {
		return err
	}
	if err := r.waitHostNetworkStatus(refreshCtx, directory, id); err != nil {
		return err
	}
	r.lastHostListApplied = appliedHostList{
		valid: true,
		mode:  desired.HostListMode,
		ipv4:  slices.Clone(desired.HostListIPv4),
		ipv6:  slices.Clone(desired.HostListIPv6),
	}
	return nil
}

// HostListStatus reports the pending and failed domains of the running
// revision's server destination list. ok is false when no revision is running
// or the running revision has no server destination list. The retained revision
// is decrypted only when its digest changes. Read-only: never triggers DNS.
func (r *Reconciler) HostListStatus() (revision int64, pending, failed []string, ok bool, err error) {
	r.mu.Lock()
	revision, digest := r.manifest.Revision, r.manifest.Digest
	if revision == 0 {
		r.mu.Unlock()
		return 0, nil, nil, false, nil
	}
	if digest != r.hostListDigest {
		state, readErr := r.readRevisionStateLocked(revision)
		if readErr != nil {
			r.mu.Unlock()
			return revision, nil, nil, false, readErr
		}
		active := state.Network != nil && state.Network.HostListed()
		var domains []string
		if active && state.Network.HostSourceList != nil {
			domains = slices.Clone(state.Network.HostSourceList.Domains)
		}
		r.hostListDigest = digest
		r.hostListActive = active
		r.hostListDomains = domains
	}
	active := r.hostListActive
	domains := r.hostListDomains
	r.mu.Unlock()
	if !active {
		return revision, nil, nil, false, nil
	}
	if len(domains) == 0 {
		return revision, nil, nil, true, nil
	}
	if r.HostList == nil {
		return revision, nil, nil, false, errors.New("host destination list resolver is not configured")
	}
	_, _, pending, failed = r.HostList.Snapshot(domains)
	return revision, pending, failed, true, nil
}

// controlAddresses resolves the panel control address into the destinations the
// helper keeps untranslated, split by family.
func controlAddresses(ctx context.Context, address string) ([]string, []string, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid panel control address %s: %w", address, err)
	}
	var resolved []netip.Addr
	if literal, err := netip.ParseAddr(host); err == nil {
		resolved = []netip.Addr{literal}
	} else if resolved, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
		return nil, nil, fmt.Errorf("cannot resolve the panel control address %s: %w", host, err)
	}
	var ipv4, ipv6 []string
	for _, ip := range resolved {
		ip = ip.Unmap().WithZone("")
		if ip.Is4() {
			ipv4 = append(ipv4, ip.String())
		} else {
			ipv6 = append(ipv6, ip.String())
		}
	}
	if len(ipv4) > hostnet.MaxPanelAddresses || len(ipv6) > hostnet.MaxPanelAddresses {
		return nil, nil, fmt.Errorf("the panel control address %s resolves to more than %d addresses of one family", host, hostnet.MaxPanelAddresses)
	}
	return ipv4, ipv6, nil
}

// hostNetworkFamily is one configured address family and the dial network that
// proves it.
type hostNetworkFamily struct {
	network string
	family  int
}

// hostNetworkFamilies is the set of families the revision configures. An
// unconfigured family is not translated and is not proven.
func hostNetworkFamilies(network desiredstate.Network) []hostNetworkFamily {
	families := []hostNetworkFamily{}
	if network.HostSourceIPv4 != "" {
		families = append(families, hostNetworkFamily{network: "tcp4", family: 4})
	}
	if network.HostSourceIPv6 != "" {
		families = append(families, hostNetworkFamily{network: "tcp6", family: 6})
	}
	return families
}

// exemptAddress is the node's core outbound address when it belongs to the family
// the rule is for: the core's own traffic must keep its own source, and an
// address of the other family cannot appear in an ip or ip6 rule.
func exemptAddress(source string, family int) string {
	ip := net.ParseIP(source)
	if ip == nil {
		return ""
	}
	if family == 4 && ip.To4() == nil {
		return ""
	}
	if family == 6 && ip.To4() != nil {
		return ""
	}
	return source
}

// controlFamilyAvailable reports whether the panel control address has an address
// of one family. A literal of the other family, or a name without a record of
// that family, is not an error: it means there is nothing to prove for that
// family, and a node may legitimately enforce IPv6 while its panel is only
// reachable over IPv4.
func controlFamilyAvailable(ctx context.Context, address string, family int) (bool, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false, fmt.Errorf("invalid panel control address %s: %w", address, err)
	}
	if literal := net.ParseIP(host); literal != nil {
		if family == 4 {
			return literal.To4() != nil, nil
		}
		return literal.To4() == nil, nil
	}
	network := "ip4"
	if family == 6 {
		network = "ip6"
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, network, host)
	if err != nil {
		return false, fmt.Errorf("cannot resolve the panel control address %s: %w", host, err)
	}
	return len(addresses) > 0, nil
}

// waitHostNetworkStatus waits for the helper to report the outcome of the desired
// file it was just handed. A status of another id is a stale report from an
// earlier publish and is ignored.
func (r *Reconciler) waitHostNetworkStatus(ctx context.Context, directory, id string) error {
	deadline := time.Now().Add(hostNetworkStatusWait)
	for {
		status, err := hostnet.ReadStatus(directory)
		switch {
		case err == nil && status.ID == id && status.OK:
			return nil
		case err == nil && status.ID == id:
			return fmt.Errorf("the host-network helper failed: %s", status.Error)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("cannot read the host-network helper status: %w", err)
		}
		if err := hostNetworkPoll(ctx, deadline); err != nil {
			return fmt.Errorf("the host-network helper did not report within %s", hostNetworkStatusWait)
		}
	}
}

// hostNetworkPoll sleeps one interval, never past the wait deadline.
func hostNetworkPoll(ctx context.Context, deadline time.Time) error {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return context.DeadlineExceeded
	}
	if remaining > hostNetworkPollInterval {
		remaining = hostNetworkPollInterval
	}
	timer := time.NewTimer(remaining)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// hostNetworkID is a fresh identifier per desired file, so a status file left
// behind by an earlier publish can never be mistaken for the answer to this one.
func hostNetworkID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
