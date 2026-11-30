package proxy

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

// guardFixture records Reality-capable Xray capabilities, with the Nginx guard
// core when installed is true, and the node's nginx_core_supported flag.
func guardFixture(t *testing.T, f *fixture, sequence uint64, supported, installed bool) {
	t.Helper()
	xray := &pb.CoreCapability{Name: "xray", Version: "26.3.27", Protocols: []*pb.ProtocolCapability{{Protocol: "vless", Inbound: true, Tcp: true}},
		ServerSettingsContractVersion: 1, ServerSettingsCombinations: []*pb.SettingsCombination{{Protocol: "vless", Direction: "inbound", Security: "reality", Transport: "tcp"}}}
	caps := &pb.Capabilities{CoreName: "xray", CoreVersion: "26.3.27", MultiCoreSupported: true, Cores: []*pb.CoreCapability{xray}}
	if installed {
		caps.Cores = append(caps.Cores, &pb.CoreCapability{Name: "nginx", Version: "1.30.8"})
	}
	ctx := context.Background()
	if _, err := f.nodes.Record(ctx, f.nodeA, &pb.AgentMessage{NodeId: f.nodeA, MessageId: "guard-capabilities", Sequence: sequence, Timestamp: timestamppb.Now(), Payload: &pb.AgentMessage_Capabilities{Capabilities: caps}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.nodes.Database.Exec("UPDATE nodes SET nginx_core_supported=?,multi_core_supported=1 WHERE id=?", supported, f.nodeA); err != nil {
		t.Fatal(err)
	}
}

func guardedInput(f *fixture, name, serverName, target string, port int) InboundInput {
	return InboundInput{Name: name, NodeID: f.nodeA, Protocol: "vless", Listen: "0.0.0.0", Port: port, Enabled: true, DefaultOutbound: "direct",
		Settings: desiredstate.ProtocolSettings{Transport: "tcp", Security: desiredstate.SecurityReality, Reality: &desiredstate.RealityServerSettings{HandshakeTarget: target, ServerNames: []string{serverName}, ShortIDs: []string{"01"}, SNIGuard: true}}}
}

func TestSaveGuardedInboundNginxUnsupported(t *testing.T) {
	f := setup(t)
	guardFixture(t, f, 1, false, false)
	if _, err := f.service.SaveInbound(context.Background(), "", guardedInput(f, "guarded", "cdn.example.com", "cdn.example.com:443", 24443)); err == nil || !strings.Contains(err.Error(), "sni_guard_core_unsupported") {
		t.Fatalf("guarded inbound saved on an Agent without nginx support: %v", err)
	}
}

func TestSaveGuardedInboundNginxSupportedNotInstalled(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	guardFixture(t, f, 1, true, false)
	if _, err := f.service.SaveInbound(ctx, "", guardedInput(f, "guarded", "cdn.example.com", "cdn.example.com:443", 24443)); err != nil {
		t.Fatalf("draft refused while nginx can still be installed: %v", err)
	}
	if _, err := f.service.Snapshot(ctx, f.nodeA, f.users); err == nil || !strings.Contains(err.Error(), "sni_guard_core_missing") {
		t.Fatalf("publication without the nginx core: %v", err)
	}
	guardFixture(t, f, 2, true, true)
	if _, err := f.service.Snapshot(ctx, f.nodeA, f.users); err != nil && strings.Contains(err.Error(), "sni_guard") {
		t.Fatalf("publication refused with the nginx core enabled: %v", err)
	}
}

func TestPublishRejectsGuardConflictAndSharedDomain(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	guardFixture(t, f, 1, true, true)
	if _, err := f.service.SaveInbound(ctx, "", guardedInput(f, "shared", "d123.cloudfront.net", "d123.cloudfront.net:443", 24443)); err == nil || !strings.Contains(err.Error(), "sni_guard_shared_domain") {
		t.Fatalf("guard on a shared CDN domain: %v", err)
	}
	for i, target := range []string{"cdn.example.com:443", "other.example.com:443"} {
		if _, err := f.service.SaveInbound(ctx, "", guardedInput(f, "guarded-"+target, "cdn.example.com", target, 24443+i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.service.Snapshot(ctx, f.nodeA, f.users); err == nil || !strings.Contains(err.Error(), "sni_guard_conflict") {
		t.Fatalf("one server name with two guard targets published: %v", err)
	}
}
