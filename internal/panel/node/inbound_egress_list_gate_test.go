package node

import (
	"errors"
	"strings"
	"testing"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

func listedGateState(core string) desiredstate.State {
	return desiredstate.State{
		NodeID:    "node",
		Outbounds: []desiredstate.Outbound{{ID: "direct", Protocol: "direct", Enabled: true}},
		Inbounds: []desiredstate.Inbound{{ID: "in1", Core: core, Enabled: true, EgressSourceIP: "192.0.2.7", EgressSourceMode: desiredstate.EgressModeOnlyListed,
			EgressSourceList: &desiredstate.EgressList{Domains: []string{"netflix.com"}}}},
		Policies: []desiredstate.Policy{{ID: "p1", Enabled: true, Match: desiredstate.Match{Domains: []string{"a.com"}}, Action: desiredstate.Action{Type: "Direct"}}},
	}
}

func listCapabilities(list bool) *pb.Capabilities {
	return &pb.Capabilities{MultiCoreSupported: true, CoreName: "xray", Cores: []*pb.CoreCapability{
		{Name: "xray", InboundEgressSourceSupported: true, InboundEgressListSupported: list},
		{Name: "sing-box", InboundEgressSourceSupported: true, InboundEgressListSupported: list},
	}}
}

func TestGateRejectsInboundListOnOldAgent(t *testing.T) {
	if err := RequireOutboundSourceSupport(listedGateState("xray"), listCapabilities(false), "HK"); !errors.Is(err, ErrInboundEgressListUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestGateRejectsInboundListOnGost(t *testing.T) {
	c := listCapabilities(true)
	c.Cores = append(c.Cores, &pb.CoreCapability{Name: "gost"})
	if err := RequireOutboundSourceSupport(listedGateState("gost"), c, "HK"); !errors.Is(err, ErrInboundEgressListUnsupportedCore) {
		t.Fatalf("got %v", err)
	}
}

func TestGateSkipsSingBoxInboundConflict(t *testing.T) {
	if err := RequireOutboundSourceSupport(listedGateState("sing-box"), listCapabilities(true), "HK"); err != nil {
		t.Fatalf("sing-box inbound: %v", err)
	}
	var conflict *desiredstate.EgressListXrayConflictError
	if err := RequireOutboundSourceSupport(listedGateState("xray"), listCapabilities(true), "HK"); !errors.As(err, &conflict) || len(conflict.Conflicts) != 1 {
		t.Fatalf("xray inbound: %v", err)
	}
}

func TestGateRequiresHelperForListedInboundUnderForcedSource(t *testing.T) {
	state := listedGateState("sing-box")
	state.Network = &desiredstate.Network{HostSourceIPv4: "198.51.100.4"}
	if err := RequireOutboundSourceSupport(state, listCapabilities(true), "HK"); !errors.Is(err, ErrHostSourceListUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestDescribeEgressConflictInboundVsNodeList(t *testing.T) {
	err := EgressConflictError([]EgressConflictDetail{{
		Conflict:    desiredstate.EgressListConflict{InboundID: "in1", Class: desiredstate.EgressConflictDomain},
		Server:      "HK",
		InboundName: "HK-01",
		InboundMode: desiredstate.EgressModeExceptListed,
		ListItems:   EgressConflictItems(desiredstate.EgressConflictDomain, nil, []string{"openai.com"}, nil, []string{"1.1.1.1/32"}, nil),
		OtherItems:  EgressConflictItems(desiredstate.EgressConflictDomain, []string{"netflix.com"}, nil, nil, nil, []string{"流媒体"}),
	}})
	want := "无法发布：服务器「HK」上节点「HK-01」的出口名单（除了名单里的）与该服务器的核心出站名单冲突。\n" +
		"两者都按域名匹配，Xray 无法同时满足。\n" +
		"节点名单：suffix:openai.com\n" +
		"核心出站名单：netflix.com、规则集「流媒体」\n" +
		"请改为另一类条件、调整策略，或把该节点换到 sing-box 核心。"
	var capability *CapabilityError
	if !errors.As(err, &capability) || capability.Message != want || !errors.Is(err, ErrEgressListXrayConflict) {
		t.Fatalf("got %q", err)
	}
}

func TestDescribeEgressConflictTruncates(t *testing.T) {
	domains := []string{"a.com", "b.com", "c.com", "d.com", "e.com", "f.com", "g.com"}
	err := EgressConflictError([]EgressConflictDetail{
		{Conflict: desiredstate.EgressListConflict{PolicyID: "p1", Class: desiredstate.EgressConflictDomain}, Server: "HK", PolicyName: "Netflix 直连",
			ListItems: domains, OtherItems: []string{"x.com"}},
		{Conflict: desiredstate.EgressListConflict{PolicyID: "p2", Class: desiredstate.EgressConflictIP}, Server: "HK", PolicyName: "P2",
			ListItems: []string{"1.1.1.1/32"}, OtherItems: []string{"8.8.8.8/32"}},
	})
	message := err.Error()
	if !strings.Contains(message, "核心出站名单：a.com、b.com、c.com、d.com、e.com 等 2 条\n") || !strings.Contains(message, "与分流策略「Netflix 直连」冲突") ||
		!strings.Contains(message, "\n\n无法发布：服务器「HK」的核心出站名单与分流策略「P2」冲突。\n两者都按IP匹配") {
		t.Fatalf("got %q", message)
	}
}
