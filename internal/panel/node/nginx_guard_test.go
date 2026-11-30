package node

import (
	"strings"
	"testing"
	"time"

	pb "proxycontrol/pkg/contracts/agentpb"
)

// The Hello flag is the only evidence that an Agent can install the Nginx guard.
func TestHelloStoresNginxCoreSupported(t *testing.T) {
	p := newRecoveryPanel(t)
	n, leaf := enrolledAgentNode(t, p)
	control := &Control{Repository: p.Repository, Authority: p.authority}
	stream := newFakeAgentStream(t, leaf, n.ID, "hello-nginx")
	stream.hello.GetHello().AgentVersion = "1.13.0"
	stream.hello.GetHello().NginxCoreSupported = true
	go func() { _ = control.Connect(stream) }()
	waitForWelcome(t, stream)
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := p.Repository.Get(p.ctx, n.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.NginxCoreSupported {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Hello.nginx_core_supported was not stored")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGuardTargetAlertOncePerFailureEpisode(t *testing.T) {
	var alerts GuardTargetAlerts
	beat := func(failures uint32) []string {
		return alerts.Observe("node-a", []*pb.CoreStatus{{Name: "nginx", Healthy: true, GuardTargets: []*pb.GuardTargetStatus{{ServerName: "cdn.example.com", Target: "cdn.example.com:443", ConsecutiveFailures: failures, LastError: "dial tcp: i/o timeout"}}}})
	}
	sent := 0
	for _, failures := range []uint32{1, 2, 3, 4, 5} {
		sent += len(beat(failures))
	}
	if sent != 1 {
		t.Fatalf("one failure episode sent %d alerts", sent)
	}
	if messages := beat(0); len(messages) != 0 {
		t.Fatalf("recovery alerted: %v", messages)
	}
	if messages := beat(3); len(messages) != 1 || !containsAll(messages[0], "cdn.example.com", "cdn.example.com:443", "3", "i/o timeout") {
		t.Fatalf("second episode: %v", messages)
	}
	// Another node's report does not touch this node's episodes.
	if messages := alerts.Observe("node-b", nil); len(messages) != 0 {
		t.Fatal(messages)
	}
	if messages := beat(4); len(messages) != 0 {
		t.Fatalf("ongoing episode alerted again: %v", messages)
	}
}

func containsAll(text string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(text, part) {
			return false
		}
	}
	return true
}
