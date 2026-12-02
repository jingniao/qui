package xray

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"proxycontrol/internal/agent/collector"
	"proxycontrol/internal/agent/hostnet"
	"proxycontrol/pkg/contracts/desiredstate"
)

func TestXrayInboundEgressListKeepsDirectAndServerPrecedence(t *testing.T) {
	state := testState(1080, 1)
	state.Network = &desiredstate.Network{OutboundSourceIP: "192.0.2.3", HostSourceIPv4: "192.0.2.4"}
	state.Outbounds[0].SourceIP = "192.0.2.2"
	state.Outbounds[0].SourceInterface = "eth0"
	in := &state.Inbounds[0]
	in.EgressSourceIP = "192.0.2.1"
	in.EgressSourceMode = desiredstate.EgressModeOnlyListed
	in.EgressSourceList = &desiredstate.EgressList{Domains: []string{"example.com"}}

	config, err := renderWithOptions(context.Background(), state, time.Unix(0, 0), RenderOptions{
		Access: true, AccessLogPath: filepath.Join(t.TempDir(), "access.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc configDocument
	if err := json.Unmarshal(config.Data, &doc); err != nil {
		t.Fatal(err)
	}
	const original = "_access_rule__direct"
	const bound = original + "~inlist~0"
	pos := slices.IndexFunc(doc.Routing.Rules, func(r route) bool { return r.OutboundTag == bound })
	if pos < 0 || pos+1 == len(doc.Routing.Rules) {
		t.Fatalf("list and fallback rules = %+v", doc.Routing.Rules)
	}
	if rule := doc.Routing.Rules[pos]; !slices.Equal(rule.InboundTag, []string{in.ID}) || !slices.Equal(rule.Domain, []string{"full:example.com"}) {
		t.Fatalf("list rule = %+v", rule)
	}
	if rule := doc.Routing.Rules[pos+1]; rule.OutboundTag != original || len(rule.Domain) != 0 {
		t.Fatalf("fallback rule = %+v", rule)
	}
	for _, out := range doc.Outbounds {
		if out.Tag == bound && (out.SendThrough != "192.0.2.1" || out.Stream == nil || out.Stream.Sockopt == nil || out.Stream.Sockopt.Interface != "" || out.Stream.Sockopt.Mark != hostnet.ListEgressMark) {
			t.Fatalf("list binding = %+v", out)
		}
		if out.Tag == original && (out.SendThrough != "192.0.2.2" || out.Stream == nil || out.Stream.Sockopt == nil || out.Stream.Sockopt.Interface != "eth0") {
			t.Fatalf("original binding = %+v", out)
		}
	}
	if config.AccessContext.Exits[bound].ID != "direct" {
		t.Fatalf("list exit = %+v", config.AccessContext.Exits[bound])
	}
}

func TestXrayInboundListMixedGroup(t *testing.T) {
	state := testState(1080, 1)
	state.Inbounds[0].EgressSourceIP = "192.0.2.10"
	state.Inbounds[0].EgressSourceMode = desiredstate.EgressModeOnlyListed
	state.Inbounds[0].EgressSourceList = &desiredstate.EgressList{Domains: []string{"example.com"}}
	doc := configDocument{
		Outbounds: []outboundConfig{
			{Tag: "_group_pool_000_", sourceID: "direct", Protocol: "freedom"},
			{Tag: "_group_pool_001_", sourceID: "proxy", Protocol: "socks"},
			{Tag: "direct", sourceID: "direct", Protocol: "freedom"},
		},
		Routing: routingConfig{
			Rules:     []route{{InboundTag: []string{"socks"}, BalancerTag: "_balancer_pool"}},
			Balancers: []balancerConfig{{Tag: "_balancer_pool", Selector: []string{"_group_pool_000_", "_group_pool_001_"}, FallbackTag: "direct"}},
		},
		accessOrigins: map[string]collector.Exit{"_group_pool_000_": {ID: "direct"}, "direct": {ID: "direct"}},
	}
	if err := applyInboundEgressList(&doc, state); err != nil {
		t.Fatal(err)
	}
	const bound = "_access_inlist_selector~0__group_pool_000_"
	if len(doc.Routing.Balancers) != 2 || len(doc.Routing.Rules) != 2 ||
		doc.Routing.Rules[0].BalancerTag != "_balancer_pool~inlist~0" ||
		doc.Routing.Rules[1].BalancerTag != "_balancer_pool" {
		t.Fatalf("original and list routes = %+v", doc.Routing)
	}
	balancer := doc.Routing.Balancers[1]
	if !slices.Equal(balancer.Selector, []string{bound, "_group_pool_001_"}) || balancer.FallbackTag != "direct~inlist~0" {
		t.Fatalf("list balancer = %+v", balancer)
	}
	event, err := collector.ParseXrayAccessLine("2026/12/02 12:00:00.000000 from 192.0.2.20:1000 accepted tcp:example.com:443 [socks -> " + bound + "]")
	if err != nil || doc.accessOrigins[event.OutboundTag].ID != "direct" || event.InboundID != "socks" {
		t.Fatalf("list access event: %+v, err=%v", event, err)
	}
}

func TestXrayAllModeInboundUnchanged(t *testing.T) {
	state := testState(1080, 1)
	state.Inbounds[0].EgressSourceIP = "192.0.2.10"
	rendered, err := renderWithOptions(context.Background(), state, time.Unix(0, 0), RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var doc configDocument
	if err := json.Unmarshal(rendered.Data, &doc); err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyInboundEgressList(&doc, state); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(doc)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("all-mode configuration changed: %s, err=%v", after, err)
	}
}

func TestXrayInboundExceptWithCoreList(t *testing.T) {
	state := testState(1080, 1)
	state.Network = &desiredstate.Network{
		OutboundSourceIP: "192.0.2.2", OutboundSourceMode: desiredstate.EgressModeOnlyListed,
		OutboundSourceList: &desiredstate.EgressList{Domains: []string{"example.com"}},
	}
	in := &state.Inbounds[0]
	in.EgressSourceIP, in.EgressSourceMode = "192.0.2.1", desiredstate.EgressModeExceptListed
	in.EgressSourceList = &desiredstate.EgressList{CIDRs: []string{"192.0.2.5/32"}}
	rendered, err := renderWithOptions(context.Background(), state, time.Unix(0, 0), RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var doc configDocument
	if err := json.Unmarshal(rendered.Data, &doc); err != nil {
		t.Fatal(err)
	}
	pos := slices.IndexFunc(doc.Routing.Rules, func(r route) bool { return r.OutboundTag == "direct_list_bound" })
	if pos < 0 || pos+2 >= len(doc.Routing.Rules) {
		t.Fatalf("list rules = %+v", doc.Routing.Rules)
	}
	core, original, bound := doc.Routing.Rules[pos], doc.Routing.Rules[pos+1], doc.Routing.Rules[pos+2]
	if !slices.Equal(core.Domain, []string{"full:example.com"}) ||
		!slices.Equal(core.IP, []string{"192.0.2.5/32"}) ||
		original.OutboundTag != "direct" || !slices.Equal(original.IP, core.IP) ||
		bound.OutboundTag != "direct~inlist~0" || len(bound.IP) != 0 {
		t.Fatalf("list rule precedence = %+v", doc.Routing.Rules)
	}
	in.EgressSourceList = &desiredstate.EgressList{Domains: []string{"another.example"}}
	if _, err := renderWithOptions(context.Background(), state, time.Unix(0, 0), RenderOptions{}); !errors.Is(err, desiredstate.ErrEgressListXrayConflict) {
		t.Fatalf("same-class conflict error = %v", err)
	}
}
