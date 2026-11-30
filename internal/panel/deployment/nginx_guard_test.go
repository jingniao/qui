package deployment

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
	"proxycontrol/pkg/contracts/release"
)

func nginxPin(architecture string) CoreUpdateInput {
	asset := "nginx-" + release.QuiNginxVersion + "-qui.1-linux-" + architecture + ".tar.gz"
	return CoreUpdateInput{Component: "nginx", Version: release.QuiNginxVersion, URL: "https://github.com/jingniao/qui/releases/download/v1.13.0/" + asset, SHA256: strings.Repeat("ab", 32)}
}

// setGuardCaps reports an Xray core that declares Reality inbounds, plus the
// Nginx guard core when installed is true.
func setGuardCaps(t *testing.T, r *Repository, nodeID string, installed bool) {
	t.Helper()
	xray := &pb.CoreCapability{Name: "xray", Version: "26.3.27", Protocols: []*pb.ProtocolCapability{{Protocol: "vless", Inbound: true, Tcp: true}},
		ServerSettingsContractVersion: 1, ServerSettingsCombinations: []*pb.SettingsCombination{{Protocol: "vless", Direction: "inbound", Security: "reality", Transport: "tcp"}}}
	c := &pb.Capabilities{CoreName: "xray", CoreVersion: "26.3.27", MultiCoreSupported: true, CoreOptionalSupported: true, Cores: []*pb.CoreCapability{xray}}
	if installed {
		c.Cores = append(c.Cores, &pb.CoreCapability{Name: "nginx", Version: release.QuiNginxVersion})
	}
	raw, err := protojson.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Database.Exec("UPDATE nodes SET capabilities_json=?,multi_core_supported=1,nginx_core_supported=1 WHERE id=?", string(raw), nodeID); err != nil {
		t.Fatal(err)
	}
}

func guardedReality(t *testing.T, name, target string) desiredstate.ProtocolSettings {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return desiredstate.ProtocolSettings{Security: desiredstate.SecurityReality, Transport: "tcp", Reality: &desiredstate.RealityServerSettings{
		PrivateKey: base64.RawURLEncoding.EncodeToString(key.Bytes()), PublicKey: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		HandshakeTarget: target, ServerNames: []string{name}, ShortIDs: []string{"0123abcd"}, SNIGuard: true}}
}

func insertGuardedInbound(t *testing.T, r *Repository, nodeID, id string, enabled bool) {
	t.Helper()
	data, err := json.Marshal(guardedReality(t, "cdn.example.com", "cdn.example.com:443"))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := r.Vault.Seal(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Database.Exec("INSERT INTO inbounds(id,name,node_id,protocol,listen,port,enabled,subscription_visible,internal_relay,default_outbound,allowed_users_json,encrypted_settings,created_at,core) VALUES(?,?,?,'vless','0.0.0.0',24443,?,0,0,'direct','[]',?,'2026-11-29T00:00:00Z','xray')", id, id, nodeID, enabled, sealed); err != nil {
		t.Fatal(err)
	}
}

func TestNginxInstallRequiresCapability(t *testing.T) {
	ctx := context.Background()
	for _, architecture := range []string{"amd64", "arm64"} {
		r, catalogue, nodeID, revision := coreNodeFixture(t, "linux/"+architecture, "xray")
		setMultiCore(t, r, nodeID, false)
		if _, err := r.QueueCoreUpdate(ctx, catalogue, nodeID, "owner", "local", revision.ID, nginxPin(architecture)); err == nil {
			t.Fatalf("%s: nginx install accepted without nginx_core_supported", architecture)
		}
		if _, err := r.Database.Exec("UPDATE nodes SET nginx_core_supported=1 WHERE id=?", nodeID); err != nil {
			t.Fatal(err)
		}
		task, err := r.QueueCoreUpdate(ctx, catalogue, nodeID, "owner", "local", revision.ID, nginxPin(architecture))
		if err != nil || !task.Adding || task.Component != "nginx" {
			t.Fatalf("%s: nginx install refused: %+v %v", architecture, task, err)
		}
	}
}

func TestRemoveNginxBlockedByGuardedInbound(t *testing.T) {
	r, audit, nodeID, revision := coreNodeFixture(t, "linux/amd64", "xray")
	setGuardCaps(t, r, nodeID, true)
	insertGuardedInbound(t, r, nodeID, "guarded", true)
	_, err := r.QueueRemoveCore(context.Background(), audit, nodeID, "nginx", "owner", "", revision.ID)
	var conflict *CoreRemovalConflict
	if !errors.As(err, &conflict) || conflict.Code != "core_in_use" || !reflect.DeepEqual(conflict.InboundIDs, []string{"guarded"}) {
		t.Fatalf("QueueRemoveCore(nginx) = %v", err)
	}
}

func TestRemoveNginxBlockedByDisabledGuardedInbound(t *testing.T) {
	r, audit, nodeID, revision := coreNodeFixture(t, "linux/amd64", "xray")
	setGuardCaps(t, r, nodeID, true)
	insertGuardedInbound(t, r, nodeID, "guarded-off", false)
	_, err := r.QueueRemoveCore(context.Background(), audit, nodeID, "nginx", "owner", "", revision.ID)
	var conflict *CoreRemovalConflict
	if !errors.As(err, &conflict) || conflict.Code != "core_in_use" || !reflect.DeepEqual(conflict.InboundIDs, []string{"guarded-off"}) {
		t.Fatalf("QueueRemoveCore(nginx) with a disabled guarded inbound = %v", err)
	}
	if _, err := r.Database.Exec("DELETE FROM inbounds WHERE id='guarded-off'"); err != nil {
		t.Fatal(err)
	}
	if task, err := r.QueueRemoveCore(context.Background(), audit, nodeID, "nginx", "owner", "", revision.ID); err != nil || task.Component != "nginx" {
		t.Fatalf("unused nginx not removable: %+v %v", task, err)
	}
}

func TestRollbackToGuardedRevisionWithoutNginxRejected(t *testing.T) {
	r, _, nodeID, _ := coreNodeFixture(t, "linux/amd64", "xray")
	state := desiredstate.State{SchemaVersion: 1, NodeID: nodeID, Inbounds: []desiredstate.Inbound{{ID: "guarded", Protocol: "vless", Enabled: true, Settings: guardedReality(t, "cdn.example.com", "cdn.example.com:443")}}}
	check := func() error {
		tx, err := r.Database.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		return validateStateCoresTx(context.Background(), tx, state)
	}
	setGuardCaps(t, r, nodeID, false)
	if err := check(); err == nil || !strings.Contains(err.Error(), "sni_guard_core_missing") {
		t.Fatalf("guarded revision accepted without nginx: %v", err)
	}
	setGuardCaps(t, r, nodeID, true)
	if err := check(); err != nil && strings.Contains(err.Error(), "sni_guard") {
		t.Fatalf("guarded revision refused with nginx enabled: %v", err)
	}
}

func TestPreviewShowsGuardRoutes(t *testing.T) {
	r, _, nodeID, _ := coreNodeFixture(t, "linux/amd64", "xray")
	state := desiredstate.State{SchemaVersion: 1, NodeID: nodeID, Logging: desiredstate.Logging{DomainOnly: true},
		Users:       []desiredstate.User{{ID: "user", Enabled: true}},
		Credentials: []desiredstate.Credential{{ID: "cred", UserID: "user", DeviceID: "device", Protocol: "vless", Secret: "6f0d4c6e-7c49-4f6f-9a52-2b8a1c3e5d71"}},
		Inbounds:    []desiredstate.Inbound{{ID: "guarded", Protocol: "vless", Listen: "0.0.0.0", Port: 24443, Enabled: true, DefaultOutbound: "direct", CredentialIDs: []string{"cred"}, Settings: guardedReality(t, "cdn.example.com", "cdn.example.com:443")}},
		Outbounds:   []desiredstate.Outbound{{ID: "direct", Protocol: "direct", Enabled: true}}}
	revision, err := r.Create(context.Background(), state, "owner", "guarded")
	if err != nil {
		t.Fatal(err)
	}
	diff, err := r.Diff(context.Background(), revision.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(diff.GuardRoutes, []GuardRouteView{{ServerName: "cdn.example.com", Target: "cdn.example.com:443"}}) {
		t.Fatalf("guard routes = %+v", diff.GuardRoutes)
	}
	encoded, err := json.Marshal(diff)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), state.Inbounds[0].Settings.Reality.PrivateKey) || strings.Contains(string(encoded), "127.0.0.1:") {
		t.Fatalf("preview exposes a key or the guard port: %s", encoded)
	}
}
