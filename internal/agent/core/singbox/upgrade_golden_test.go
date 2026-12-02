package singbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"proxycontrol/pkg/contracts/desiredstate"
)

// upgradeGoldenScenarios cover the configurations v1.14.0 already rendered
// that the per-inbound egress lists touch: an inbound egress IP for all
// traffic and the node's core outbound list in both modes. Their golden files
// were rendered by v1.14.0 (44c92f0), so an upgraded Agent must render the
// same bytes for an unchanged state.
func upgradeGoldenScenarios() []goldenScenario {
	base := func() desiredstate.State {
		return desiredstate.State{
			SchemaVersion: 1, Revision: 1, NodeID: "golden-node", Logging: desiredstate.Logging{DomainOnly: true},
			Users:       []desiredstate.User{{ID: "user", Enabled: true}},
			Credentials: []desiredstate.Credential{{ID: "device-credential", UserID: "user", DeviceID: "device", Protocol: "socks5", Username: "golden-user", Secret: "golden-socks-secret"}},
			Inbounds:    []desiredstate.Inbound{{ID: "entry", Protocol: "socks5", Listen: "127.0.0.1", Port: 1080, Enabled: true, CredentialIDs: []string{"device-credential"}, DefaultOutbound: "direct"}},
			Outbounds: []desiredstate.Outbound{
				{ID: "direct", Protocol: "direct", Enabled: true},
				{ID: "block", Protocol: "block", Enabled: true},
				{ID: "egress-proxy", Protocol: "http", Address: "198.51.100.20", Port: 8080, Enabled: true},
			},
			OutboundGroups: []desiredstate.OutboundGroup{{ID: "egress-pool", Strategy: "primary", ProbeURL: "https://probe.example.test/generate_204", ProbeInterval: 30, Failover: "Direct", Members: []desiredstate.GroupMember{{OutboundID: "direct", Priority: 1, Weight: 1}, {OutboundID: "egress-proxy", Priority: 2, Weight: 1}}}},
			Policies: []desiredstate.Policy{
				{ID: "direct-range", Name: "direct range", Enabled: true, Priority: 10, Match: desiredstate.Match{CIDRs: []string{"203.0.113.0/24"}}, Action: desiredstate.Action{Type: "Direct"}},
				{ID: "pool-range", Name: "pool range", Enabled: true, Priority: 20, Match: desiredstate.Match{CIDRs: []string{"198.18.0.0/15"}}, Action: desiredstate.Action{Type: "OutboundGroup", TargetID: "egress-pool", Failover: "Direct"}},
			},
		}
	}
	coreList := func(mode string) *desiredstate.Network {
		return &desiredstate.Network{
			OutboundSourceIP: "192.0.2.2", HostSourceIPv4: "192.0.2.3", OutboundSourceMode: mode,
			OutboundSourceList: &desiredstate.EgressList{Domains: []string{"listed.example"}, Suffixes: []string{"listed.example.net"}, Keywords: []string{"listedword"}},
		}
	}
	inboundAll := base()
	inboundAll.Inbounds[0].EgressSourceIP = "192.0.2.10"
	onlyListed := base()
	onlyListed.Network = coreList(desiredstate.EgressModeOnlyListed)
	exceptListed := base()
	exceptListed.Network = coreList(desiredstate.EgressModeExceptListed)
	combined := base()
	combined.Network = coreList(desiredstate.EgressModeOnlyListed)
	combined.Inbounds = append(combined.Inbounds, desiredstate.Inbound{ID: "entry-ip", Protocol: "socks5", Listen: "127.0.0.1", Port: 1081, Enabled: true, CredentialIDs: []string{"device-credential"}, DefaultOutbound: "direct", EgressSourceIP: "192.0.2.10"})
	return []goldenScenario{
		{name: "upgrade-inbound-egress-all", state: inboundAll},
		{name: "upgrade-core-list-only", state: onlyListed},
		{name: "upgrade-core-list-except", state: exceptListed},
		{name: "upgrade-core-list-inbound-egress", state: combined},
	}
}

func TestUpgradeGoldenRenderedConfigurations(t *testing.T) {
	for _, scenario := range upgradeGoldenScenarios() {
		t.Run(scenario.name, func(t *testing.T) {
			rendered, err := renderWithOptions(context.Background(), scenario.state, goldenAt, goldenOptions)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", scenario.name+".json")
			golden, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("missing golden file: %v", err)
			}
			if string(golden) != string(rendered.Data) {
				t.Fatalf("%s does not match the rendered configuration:\n--- golden ---\n%s\n--- rendered ---\n%s", path, golden, rendered.Data)
			}
		})
	}
}
