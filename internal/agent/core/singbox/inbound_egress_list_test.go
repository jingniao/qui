package singbox

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"testing"

	"proxycontrol/internal/agent/collector"
	"proxycontrol/internal/agent/hostnet"
	"proxycontrol/pkg/contracts/desiredstate"
)

func TestSingBoxInboundListTerminalAndSharedIP(t *testing.T) {
	state := stateFixture(t, "http", 1080)
	state.Network = &desiredstate.Network{
		OutboundSourceIP: "192.0.2.2", OutboundSourceMode: desiredstate.EgressModeOnlyListed,
		OutboundSourceList: &desiredstate.EgressList{Domains: []string{"example.com"}},
		HostSourceIPv4:     "192.0.2.3",
	}
	state.Inbounds[0].EgressSourceIP = "192.0.2.1"
	listed := state.Inbounds[0]
	listed.ID, listed.Port = "listed", 1081
	listed.EgressSourceMode = desiredstate.EgressModeExceptListed
	listed.EgressSourceList = &desiredstate.EgressList{Domains: []string{"example.com"}}
	state.Inbounds = append(state.Inbounds, listed)

	rendered, err := Render(context.Background(), state, goldenAt)
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(rendered.Data, &doc); err != nil {
		t.Fatal(err)
	}
	const bound = "direct~inlist~0"
	pos := slices.IndexFunc(doc.Route.Rules, func(r route) bool { return r.Outbound == bound })
	if pos < 2 {
		t.Fatalf("expected original and server list rules before the inbound clone: %+v", doc.Route.Rules)
	}
	cloneRule := doc.Route.Rules[pos]
	if cloneRule.Type != "logical" || cloneRule.Mode != "and" ||
		!slices.ContainsFunc(cloneRule.Rules, func(r route) bool { return slices.Equal(r.Inbound, []string{listed.ID}) }) ||
		doc.Route.Rules[pos-1].Outbound != "direct" || doc.Route.Rules[pos-2].Outbound != "direct_list_bound" {
		t.Fatalf("unexpected list rule precedence: %+v", doc.Route.Rules)
	}
	for _, r := range doc.Route.Rules {
		if r.Outbound == "direct~egress~0" && !slices.Equal(r.Inbound, []string{"entry"}) {
			t.Fatalf("all-mode clone leaked into the listed inbound: %+v", r)
		}
	}
	i := slices.IndexFunc(doc.Outbounds, func(o outbound) bool { return o.Tag == bound })
	if i < 0 || doc.Outbounds[i].Inet4BindAddress != "192.0.2.1" || doc.Outbounds[i].RoutingMark != hostnet.ListEgressMark {
		t.Fatalf("unexpected list outbound: %+v", doc.Outbounds)
	}
}

func TestSingBoxInboundListMixedGroup(t *testing.T) {
	state := stateFixture(t, "http", 1080)
	in := &state.Inbounds[0]
	in.EgressSourceIP, in.EgressSourceMode = "192.0.2.10", desiredstate.EgressModeOnlyListed
	in.EgressSourceList = &desiredstate.EgressList{Domains: []string{"example.com"}}
	doc := document{
		Outbounds: []outbound{
			{Tag: "direct", Type: "direct", BindInterface: "eth0"},
			{Tag: "proxy", Type: "http"},
			{Tag: "group", Type: "urltest", Outbounds: []string{"direct", "proxy"}},
		},
		Route: routeOptions{Rules: []route{{
			Inbound: []string{in.ID}, Outbound: "group",
			origin: collector.Exit{ID: "pool", NativeTag: "group"},
			candidates: map[string]collector.Exit{
				"direct": {ID: "direct", NativeTag: "direct"},
				"proxy":  {ID: "proxy", NativeTag: "proxy"},
			},
		}}},
	}
	if err := applyInboundEgressList(&doc, state, renderOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(doc.Outbounds) != 5 || len(doc.Route.Rules) != 2 {
		t.Fatalf("routes or outbounds missing: %+v", doc)
	}
	bound, group := doc.Outbounds[3], doc.Outbounds[4]
	if bound.Tag != "direct~inlist~0" || bound.Inet4BindAddress != "192.0.2.10" || bound.BindInterface != "" ||
		group.Tag != "group~inlist~0" || group.Type != "urltest" || !slices.Equal(group.Outbounds, []string{bound.Tag, "proxy"}) {
		t.Fatalf("unexpected group and direct bindings: %+v %+v", group, bound)
	}
	selected, original := doc.Route.Rules[0], doc.Route.Rules[1]
	if selected.Outbound != group.Tag || selected.origin.ID != "pool" || selected.candidates[bound.Tag].ID != "direct" ||
		selected.candidates["proxy"].NativeTag != "proxy" || original.Outbound != "group" {
		t.Fatalf("list route lost selection or access origin: %+v", selected)
	}
}

func TestSingBoxAllModeInboundUnchanged(t *testing.T) {
	state := stateFixture(t, "http", 1080)
	state.Inbounds[0].EgressSourceIP = "192.0.2.10"
	rendered, err := Render(context.Background(), state, goldenAt)
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(rendered.Data, &doc); err != nil {
		t.Fatal(err)
	}
	before, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyInboundEgressList(&doc, state, renderOptions{}); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(doc)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("all-mode configuration changed: %s, err=%v", after, err)
	}
}
