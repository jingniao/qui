package desiredstate

import (
	"errors"
	"net"
	"sort"
	"strings"
)

// ErrSNIGuardConflict reports two guarded Reality inbounds that send one server
// name to different handshake targets: the guard's SNI map has one entry per name.
var ErrSNIGuardConflict = errors.New("sni_guard_conflict")

// ErrSNIGuardSharedDomain reports a guarded server name or handshake target on a
// CDN platform domain shared by every tenant of that platform.
var ErrSNIGuardSharedDomain = errors.New("sni_guard_shared_domain")

// SharedCDNSuffixes are platform domains whose tenants share one wildcard
// certificate. The guard relies on the CDN refusing an SNI/Host mismatch across
// customers, which was verified only for customers' own domains, so a guard in
// front of these names would not stop anyone. This is the single list.
var SharedCDNSuffixes = []string{"cloudfront.net", "workers.dev", "pages.dev"}

// GuardRoute is one entry of the Nginx guard's SNI whitelist: connections whose
// ClientHello names ServerName are passed through to Target unchanged.
type GuardRoute struct {
	ServerName string
	Target     string
}

// guarded reports whether an inbound sends its Reality handshake through the guard.
func (in Inbound) guarded() bool {
	return in.Enabled && in.Settings.Security == SecurityReality && in.Settings.Reality != nil && in.Settings.Reality.SNIGuard
}

// GuardRoutes returns the guard whitelist of this state: one route per server
// name of every enabled guarded Reality inbound, lower-cased and sorted. Nginx
// matches the SNI case-insensitively, so names differing only in case are one
// route; Validate has already refused such a name with two targets.
func (s State) GuardRoutes() []GuardRoute {
	targets := map[string]string{}
	for _, in := range s.Inbounds {
		if !in.guarded() {
			continue
		}
		for _, name := range in.Settings.Reality.ServerNames {
			targets[strings.ToLower(name)] = in.Settings.Reality.HandshakeTarget
		}
	}
	routes := make([]GuardRoute, 0, len(targets))
	for name, target := range targets {
		routes = append(routes, GuardRoute{ServerName: name, Target: target})
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i].ServerName < routes[j].ServerName })
	return routes
}

// WithGuardTarget returns a copy in which every guarded inbound's handshake
// target is the local guard listener. The input is not modified.
func (s State) WithGuardTarget(target string) State {
	r := s
	r.Inbounds = make([]Inbound, len(s.Inbounds))
	for i, in := range s.Inbounds {
		if in.guarded() {
			reality := *in.Settings.Reality
			reality.HandshakeTarget = target
			in.Settings.Reality = &reality
		}
		r.Inbounds[i] = in
	}
	return r
}

// validateGuardRoutes refuses one server name mapped to two targets by guarded
// inbounds, enabled or not: a disabled one would otherwise fail only when it is
// enabled again. Unguarded inbounds keep dialing their own target and do not
// take part. Names are compared lower-cased, as the guard matches them.
func (s State) validateGuardRoutes() error {
	targets := map[string]string{}
	for _, in := range s.Inbounds {
		if in.Settings.Security != SecurityReality || in.Settings.Reality == nil || !in.Settings.Reality.SNIGuard {
			continue
		}
		for _, name := range in.Settings.Reality.ServerNames {
			name = strings.ToLower(name)
			if existing, ok := targets[name]; ok && !strings.EqualFold(existing, in.Settings.Reality.HandshakeTarget) {
				return ErrSNIGuardConflict
			}
			targets[name] = in.Settings.Reality.HandshakeTarget
		}
	}
	return nil
}

// validateGuardDomains refuses guarded names and targets under a shared CDN
// platform domain. ValidateHandshake has already checked the target's form.
func (r *RealityServerSettings) validateGuardDomains() error {
	host, _, _ := net.SplitHostPort(r.HandshakeTarget)
	for _, name := range append([]string{host}, r.ServerNames...) {
		name = strings.ToLower(strings.TrimSuffix(name, "."))
		for _, suffix := range SharedCDNSuffixes {
			if name == suffix || strings.HasSuffix(name, "."+suffix) {
				return ErrSNIGuardSharedDomain
			}
		}
	}
	return nil
}
