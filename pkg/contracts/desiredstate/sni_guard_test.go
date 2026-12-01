package desiredstate

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

// guardInbound returns a public VLESS Reality inbound with its own credential,
// one server name and the guard switched on or off.
func guardInbound(t *testing.T, id string, port int, name, target string, guard bool) Inbound {
	t.Helper()
	reality := testReality(t)
	reality.ServerNames = []string{name}
	reality.HandshakeTarget = target
	reality.SNIGuard = guard
	return Inbound{ID: id, Enabled: true, Protocol: "vless", Listen: "0.0.0.0", Port: port, DefaultOutbound: "direct", CredentialIDs: []string{"cred-" + id},
		Settings: ProtocolSettings{Security: SecurityReality, Transport: "tcp", Reality: reality}}
}

func guardState(inbounds ...Inbound) State {
	s := valid()
	s.Inbounds = inbounds
	s.Users = []User{{ID: "user", Enabled: true}}
	for _, in := range inbounds {
		s.Credentials = append(s.Credentials, Credential{ID: in.CredentialIDs[0], UserID: "user", DeviceID: "device-" + in.ID, Protocol: "vless", Secret: "6f0d4c6e-7c49-4f6f-9a52-2b8a1c3e5d71"})
	}
	return s
}

func TestGuardRoutesCollectsEnabledGuardedReality(t *testing.T) {
	s := guardState(
		guardInbound(t, "b", 8444, "b.example.com", "b.example.com:443", true),
		guardInbound(t, "a", 8443, "a.example.com", "a.example.com:443", true),
	)
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	want := []GuardRoute{{ServerName: "a.example.com", Target: "a.example.com:443"}, {ServerName: "b.example.com", Target: "b.example.com:443"}}
	if got := s.GuardRoutes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %+v, want %+v", got, want)
	}
}

func TestGuardRoutesSkipDisabled(t *testing.T) {
	in := guardInbound(t, "a", 8443, "a.example.com", "a.example.com:443", true)
	in.Enabled = false
	if got := guardState(in).GuardRoutes(); len(got) != 0 {
		t.Fatalf("disabled guarded inbound produced routes %+v", got)
	}
}

func TestGuardRoutesIgnoreUnguardedInbounds(t *testing.T) {
	s := guardState(
		guardInbound(t, "plain", 8443, "x.example.com", "y.example.com:443", false),
		guardInbound(t, "guarded", 8444, "x.example.com", "x.example.com:443", true),
	)
	if err := s.Validate(); err != nil {
		t.Fatalf("unguarded inbound conflicted with a guarded one: %v", err)
	}
	want := []GuardRoute{{ServerName: "x.example.com", Target: "x.example.com:443"}}
	if got := s.GuardRoutes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %+v, want %+v", got, want)
	}
}

func TestValidateRejectsGuardConflict(t *testing.T) {
	s := guardState(
		guardInbound(t, "a", 8443, "x.example.com", "x.example.com:443", true),
		guardInbound(t, "b", 8444, "x.example.com", "y.example.com:443", true),
	)
	if err := s.Validate(); !errors.Is(err, ErrSNIGuardConflict) {
		t.Fatalf("Validate() = %v, want %v", err, ErrSNIGuardConflict)
	}
	// The same name to the same target on two inbounds is one route.
	s = guardState(
		guardInbound(t, "a", 8443, "x.example.com", "x.example.com:443", true),
		guardInbound(t, "b", 8444, "x.example.com", "x.example.com:443", true),
	)
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := s.GuardRoutes(); len(got) != 1 {
		t.Fatalf("duplicate route not merged: %+v", got)
	}
	// Nginx matches the SNI case-insensitively: a name differing only in case
	// is the same route and may not point elsewhere.
	s = guardState(
		guardInbound(t, "a", 8443, "x.example.com", "x.example.com:443", true),
		guardInbound(t, "b", 8444, "X.Example.com", "y.example.com:443", true),
	)
	if err := s.Validate(); !errors.Is(err, ErrSNIGuardConflict) {
		t.Fatalf("Validate() = %v, want %v for a name differing in case", err, ErrSNIGuardConflict)
	}
	s = guardState(
		guardInbound(t, "a", 8443, "x.example.com", "x.example.com:443", true),
		guardInbound(t, "b", 8444, "X.Example.com", "X.example.com:443", true),
	)
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := s.GuardRoutes(); len(got) != 1 || got[0].ServerName != "x.example.com" {
		t.Fatalf("names differing in case not merged into one lower-case route: %+v", got)
	}
}

func TestValidateRejectsGuardSharedDomain(t *testing.T) {
	for _, item := range []struct{ name, target string }{
		{"d123.cloudfront.net", "own.example.com:443"},
		{"own.example.com", "foo.workers.dev:443"},
		{"pages.dev", "own.example.com:443"},
	} {
		s := guardState(guardInbound(t, "a", 8443, item.name, item.target, true))
		if err := s.Validate(); !errors.Is(err, ErrSNIGuardSharedDomain) {
			t.Fatalf("%+v: Validate() = %v, want %v", item, err, ErrSNIGuardSharedDomain)
		}
		s = guardState(guardInbound(t, "a", 8443, item.name, item.target, false))
		if err := s.Validate(); err != nil {
			t.Fatalf("%+v without guard: %v", item, err)
		}
	}
	// A name that only ends with the same letters is not under the suffix.
	if err := guardState(guardInbound(t, "a", 8443, "mycloudfront.net", "mycloudfront.net:443", true)).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSNIGuardRequiresReality(t *testing.T) {
	in := guardInbound(t, "a", 8443, "a.example.com", "a.example.com:443", true)
	in.Settings.Security = "tls"
	if err := guardState(in).Validate(); err == nil {
		t.Fatal("sni_guard accepted on a TLS inbound")
	}
}

func TestWithGuardTargetDoesNotMutate(t *testing.T) {
	s := guardState(
		guardInbound(t, "guarded", 8443, "a.example.com", "a.example.com:443", true),
		guardInbound(t, "plain", 8444, "b.example.com", "b.example.com:443", false),
	)
	rewritten := s.WithGuardTarget("127.0.0.1:40001")
	if s.Inbounds[0].Settings.Reality.HandshakeTarget != "a.example.com:443" {
		t.Fatal("WithGuardTarget mutated its input")
	}
	if rewritten.Inbounds[0].Settings.Reality.HandshakeTarget != "127.0.0.1:40001" {
		t.Fatalf("guarded target = %q", rewritten.Inbounds[0].Settings.Reality.HandshakeTarget)
	}
	if rewritten.Inbounds[1].Settings.Reality.HandshakeTarget != "b.example.com:443" {
		t.Fatal("unguarded inbound was rewritten")
	}
	if !reflect.DeepEqual(rewritten.Inbounds[0].Settings.Reality.ServerNames, []string{"a.example.com"}) {
		t.Fatal("server names changed")
	}
}

func TestNginxIsNotUserCore(t *testing.T) {
	if !KnownCore(CoreNginx) || CarriesUsers(CoreNginx) {
		t.Fatal("nginx must be a known core that carries no users")
	}
	in := guardInbound(t, "a", 8443, "a.example.com", "a.example.com:443", true)
	in.Core = CoreNginx
	if err := guardState(in).Validate(); err == nil {
		t.Fatal("an inbound was assigned to the nginx core")
	}
	if got := guardState(guardInbound(t, "a", 8443, "a.example.com", "a.example.com:443", true)).ForCore(CoreNginx, CoreXray); len(got.Inbounds) != 0 {
		t.Fatalf("nginx received inbounds: %+v", got.Inbounds)
	}
}

func TestValidateRejectsGuardConflictWithDisabledInbound(t *testing.T) {
	off := guardInbound(t, "b", 8444, "x.example.com", "y.example.com:443", true)
	off.Enabled = false
	if err := guardState(guardInbound(t, "a", 8443, "x.example.com", "x.example.com:443", true), off).Validate(); !errors.Is(err, ErrSNIGuardConflict) {
		t.Fatalf("Validate() = %v, want %v", err, ErrSNIGuardConflict)
	}
}

// The Nginx guard renders no policy: its capability entry (every policy flag
// false) must not block keyword, rule-set or expanded policies.
func TestGuardCoreDoesNotBlockPolicyCapabilities(t *testing.T) {
	many := make([]string, MaxPolicyMatchers+1)
	for i := range many {
		many[i] = fmt.Sprintf("d%d.example.com", i)
	}
	s := State{Policies: []Policy{{Name: "p", Enabled: true, Match: Match{Keywords: []string{"video"}, RuleSets: []RuleSet{{}}, Domains: many}}}}
	cores := []CoreKeywordCapability{{Name: CoreXray, DomainKeywordSupported: true, ExpandedPolicySupported: true, NativeRuleSetsSupported: true}, {Name: CoreNginx}}
	if err := RequireKeywordSupport(s, cores); err != nil {
		t.Fatalf("keywords: %v", err)
	}
	if err := RequireNativeRuleSetSupport(s, cores); err != nil {
		t.Fatalf("rule sets: %v", err)
	}
	if err := RequireExpandedPolicySupport(s, cores); err != nil {
		t.Fatalf("expanded: %v", err)
	}
}
