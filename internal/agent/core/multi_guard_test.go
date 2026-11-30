package core

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"

	"proxycontrol/pkg/contracts/desiredstate"
)

// recordingCore remembers the state each Render received.
type recordingCore struct {
	*fakeMultiCore
	rendered []desiredstate.State
}

func (r *recordingCore) Render(ctx context.Context, s desiredstate.State) (RenderedConfig, error) {
	r.rendered = append(r.rendered, s)
	return r.fakeMultiCore.Render(ctx, s)
}

// fakeGuard is the nginx core: it records the injected routes and port.
type fakeGuard struct {
	*fakeMultiCore
	routes []desiredstate.GuardRoute
	ports  []int
}

func (g *fakeGuard) SetGuard(routes []desiredstate.GuardRoute, port int) {
	g.routes = routes
	g.ports = append(g.ports, port)
}

// guardTestState is a valid revision with one Reality inbound on the primary
// core, guarded or not.
func guardTestState(t *testing.T, guard bool) desiredstate.State {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	reality := &desiredstate.RealityServerSettings{PrivateKey: base64.RawURLEncoding.EncodeToString(key.Bytes()), PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		HandshakeTarget: "cdn.example.com:443", ServerNames: []string{"cdn.example.com"}, ShortIDs: []string{"0123abcd"}, SNIGuard: guard}
	return desiredstate.State{SchemaVersion: 1, Revision: 1, NodeID: "node-a", Logging: desiredstate.Logging{DomainOnly: true},
		Users:       []desiredstate.User{{ID: "user", Enabled: true}},
		Credentials: []desiredstate.Credential{{ID: "cred", UserID: "user", DeviceID: "device", Protocol: "vless", Secret: "6f0d4c6e-7c49-4f6f-9a52-2b8a1c3e5d71"}},
		Inbounds: []desiredstate.Inbound{{ID: "reality", Enabled: true, Protocol: "vless", Listen: "0.0.0.0", Port: 8443, DefaultOutbound: "direct", CredentialIDs: []string{"cred"},
			Settings: desiredstate.ProtocolSettings{Security: desiredstate.SecurityReality, Transport: "tcp", Reality: reality}}},
		Outbounds: []desiredstate.Outbound{{ID: "direct", Protocol: "direct", Enabled: true}}}
}

func guardFixture(t *testing.T, withGuard bool) (*MultiRuntime, *recordingCore, *fakeGuard) {
	t.Helper()
	events := []string{}
	user := &recordingCore{fakeMultiCore: &fakeMultiCore{name: desiredstate.CoreXray, events: &events}}
	guard := &fakeGuard{fakeMultiCore: &fakeMultiCore{name: desiredstate.CoreNginx, events: &events}}
	runtimes := []Runtime{user}
	if withGuard {
		runtimes = append(runtimes, guard)
	}
	m, err := NewMultiRuntime(runtimes...)
	if err != nil {
		t.Fatal(err)
	}
	return m, user, guard
}

func TestNginxOrderedFirst(t *testing.T) {
	m, _, _ := guardFixture(t, true)
	if m.names[0] != desiredstate.CoreNginx || m.primary != desiredstate.CoreXray {
		t.Fatalf("names = %v, primary = %q", m.names, m.primary)
	}
}

func TestGuardRewritesUserCoreTarget(t *testing.T) {
	m, user, guard := guardFixture(t, true)
	r, err := m.Render(context.Background(), guardTestState(t, true))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Cores[desiredstate.CoreNginx]; !ok {
		t.Fatalf("guard not rendered: %v", r.Cores)
	}
	if len(guard.ports) == 0 || guard.ports[0] == 0 {
		t.Fatal("guard port not injected")
	}
	want := net.JoinHostPort("127.0.0.1", strconv.Itoa(guard.ports[0]))
	for _, s := range user.rendered {
		if got := s.Inbounds[0].Settings.Reality.HandshakeTarget; got != want {
			t.Fatalf("user core target = %q, want %q", got, want)
		}
	}
	if len(guard.routes) != 1 || guard.routes[0].Target != "cdn.example.com:443" {
		t.Fatalf("guard routes = %+v", guard.routes)
	}
}

func TestNoGuardRoutesNginxInactive(t *testing.T) {
	m, user, guard := guardFixture(t, true)
	r, err := m.Render(context.Background(), guardTestState(t, false))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Cores[desiredstate.CoreNginx]; ok || len(guard.ports) != 0 {
		t.Fatal("guard rendered without guarded inbounds")
	}
	if got := user.rendered[0].Inbounds[0].Settings.Reality.HandshakeTarget; got != "cdn.example.com:443" {
		t.Fatalf("unguarded target rewritten to %q", got)
	}
}

func TestGuardWithoutNginxRuntimeFails(t *testing.T) {
	m, _, _ := guardFixture(t, false)
	_, err := m.Render(context.Background(), guardTestState(t, true))
	if !errors.Is(err, ErrSNIGuardCoreMissing) || !strings.Contains(err.Error(), "sni_guard_core_missing") {
		t.Fatalf("Render() = %v, want %v", err, ErrSNIGuardCoreMissing)
	}
}

func TestGuardPortStableAcrossRenders(t *testing.T) {
	m, _, guard := guardFixture(t, true)
	for range 2 {
		if _, err := m.Render(context.Background(), guardTestState(t, true)); err != nil {
			t.Fatal(err)
		}
	}
	for _, port := range guard.ports {
		if port != guard.ports[0] {
			t.Fatalf("guard port changed between renders: %v", guard.ports)
		}
	}
}

func TestGuardPortAdoptedFromHandoverMaterial(t *testing.T) {
	m, user, guard := guardFixture(t, true)
	m.adoptGuardPortLocked(map[string]RuntimeMaterial{
		desiredstate.CoreXray:  {PrivatePorts: []PrivatePort{{Port: 40123, Purpose: "guard-40123"}}},
		desiredstate.CoreNginx: {PrivatePorts: []PrivatePort{{Port: 40123, Purpose: GuardPortPurpose}}},
	})
	if _, err := m.Render(context.Background(), guardTestState(t, true)); err != nil {
		t.Fatal(err)
	}
	if guard.ports[0] != 40123 || user.rendered[0].Inbounds[0].Settings.Reality.HandshakeTarget != "127.0.0.1:40123" {
		t.Fatalf("adopted port not used: guard %v, target %q", guard.ports, user.rendered[0].Inbounds[0].Settings.Reality.HandshakeTarget)
	}
}

// Supervisor recovery, a targeted core update and restart-core all go through
// RestoreCore: it must keep the guard running and keep the user cores on it,
// never fall back to the direct handshake target.
func TestRestoreCoreKeepsGuard(t *testing.T) {
	m, user, guard := guardFixture(t, true)
	ctx := context.Background()
	state := guardTestState(t, true)
	r, err := m.Render(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(ctx, r); err != nil {
		t.Fatal(err)
	}
	*guard.events = nil
	if err := m.RestoreCore(ctx, desiredstate.CoreNginx, state); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*guard.events, ",") != "validate:nginx,apply:nginx" || !m.expected[desiredstate.CoreNginx] {
		t.Fatalf("guard restore events %v expected=%v", *guard.events, m.expected[desiredstate.CoreNginx])
	}
	user.rendered = nil
	if err := m.RestoreCore(ctx, desiredstate.CoreXray, state); err != nil {
		t.Fatal(err)
	}
	want := net.JoinHostPort("127.0.0.1", strconv.Itoa(guard.ports[0]))
	if got := user.rendered[0].Inbounds[0].Settings.Reality.HandshakeTarget; got != want {
		t.Fatalf("restored user core target = %q, want %q", got, want)
	}
}

func TestRestoreCoreWithoutNginxFails(t *testing.T) {
	m, _, _ := guardFixture(t, false)
	if err := m.RestoreCore(context.Background(), desiredstate.CoreXray, guardTestState(t, true)); !errors.Is(err, ErrSNIGuardCoreMissing) {
		t.Fatalf("RestoreCore() = %v, want %v", err, ErrSNIGuardCoreMissing)
	}
}

// "Install and enable" adds nginx to a running Agent: it must still switch
// before the user cores that point at it.
func TestAddIdleNginxOrderedFirst(t *testing.T) {
	m, _, guard := guardFixture(t, false)
	if err := m.AddIdle(guard); err != nil {
		t.Fatal(err)
	}
	if m.names[0] != desiredstate.CoreNginx || m.primary != desiredstate.CoreXray {
		t.Fatalf("names = %v, primary = %q", m.names, m.primary)
	}
}

// Turning the guard off: the user cores leave it first, then it stops.
func TestGuardClosedAfterUserCores(t *testing.T) {
	m, user, guard := guardFixture(t, true)
	ctx := context.Background()
	for i, on := range []bool{true, false} {
		state := guardTestState(t, on)
		state.Revision = int64(i + 1)
		r, err := m.Render(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		*user.events = nil
		if _, err := m.Apply(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(*guard.events, ","); got != "validate:xray,apply:xray,close:nginx" {
		t.Fatalf("switch order = %s", got)
	}
}
