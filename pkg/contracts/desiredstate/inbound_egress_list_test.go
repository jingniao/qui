package desiredstate

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestInboundAllModeKeepsBytes(t *testing.T) {
	b, err := json.Marshal(Inbound{EgressSourceIP: "192.0.2.7", ID: "in1", Protocol: "socks5", Listen: "127.0.0.1", Port: 1080, Enabled: true, DefaultOutbound: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "egress_source_mode") || strings.Contains(string(b), "egress_source_list") {
		t.Fatalf("all mode serialized list fields: %s", b)
	}
}

func listedValid() State {
	s := valid()
	s.Inbounds[0].EgressSourceIP = "192.0.2.7"
	s.Inbounds[0].EgressSourceMode = EgressModeOnlyListed
	s.Inbounds[0].EgressSourceList = &EgressList{Domains: []string{"netflix.com"}}
	return s
}

func TestInboundEgressListValidate(t *testing.T) {
	if err := listedValid().Validate(); err != nil {
		t.Fatalf("valid listed inbound rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Inbound){
		"no ip":        func(in *Inbound) { in.EgressSourceIP = "" },
		"empty list":   func(in *Inbound) { in.EgressSourceList = &EgressList{} },
		"list no mode": func(in *Inbound) { in.EgressSourceMode = "" },
		"bad mode":     func(in *Inbound) { in.EgressSourceMode = "listed" },
		"gost":         func(in *Inbound) { in.Core = CoreGost; in.EgressSourceIP = "" },
	} {
		s := listedValid()
		mutate(&s.Inbounds[0])
		err := s.Validate()
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if name == "gost" && err.Error() != "inbound_egress_list_unsupported_core" {
			t.Errorf("gost: %v", err)
		}
	}
}

func TestInboundListedDirectOutboundsIncludesBound(t *testing.T) {
	s := State{Outbounds: []Outbound{
		{ID: "direct", Protocol: "direct", Enabled: true},
		{ID: "bound", Protocol: "direct", Enabled: true, SourceIP: "192.0.2.9"},
		{ID: "host", Protocol: "direct", Enabled: true, UseHostNetwork: true},
		{ID: "off", Protocol: "direct"},
		{ID: "proxy", Protocol: "socks5", Enabled: true},
	}}
	if got := s.InboundListedDirectOutbounds(); !reflect.DeepEqual(got, []string{"direct", "bound"}) {
		t.Fatalf("got %v", got)
	}
}

func conflictState() State {
	return State{
		NodeID:    "node-a",
		Outbounds: []Outbound{{ID: "direct", Protocol: "direct", Enabled: true}},
		Inbounds: []Inbound{{ID: "in1", Enabled: true, EgressSourceIP: "192.0.2.7", EgressSourceMode: EgressModeOnlyListed,
			EgressSourceList: &EgressList{Domains: []string{"netflix.com"}}}},
		Policies: []Policy{{ID: "p1", Enabled: true, Match: Match{Domains: []string{"a.com"}}, Action: Action{Type: "Direct"}}},
	}
}

func conflictsOf(t *testing.T, err error) []EgressListConflict {
	t.Helper()
	if err == nil {
		return nil
	}
	var conflict *EgressListXrayConflictError
	if !errors.As(err, &conflict) || !errors.Is(err, ErrEgressListXrayConflict) {
		t.Fatalf("unexpected error %v", err)
	}
	return conflict.Conflicts
}

func TestEgressListXrayConflictsInboundPolicy(t *testing.T) {
	s := conflictState()
	got := conflictsOf(t, EgressListXrayConflicts(s, true, map[string]bool{"in1": true}))
	if !reflect.DeepEqual(got, []EgressListConflict{{InboundID: "in1", PolicyID: "p1", Class: "domain"}}) {
		t.Fatalf("got %+v", got)
	}
	if err := EgressListXrayConflicts(s, true, map[string]bool{}); err != nil {
		t.Fatalf("inbound not rendered by Xray: %v", err)
	}
}

func TestEgressListXrayConflictsOnlyForInboundPolicyScope(t *testing.T) {
	s := conflictState()
	s.Inbounds[0].CredentialIDs = []string{"alice"}
	s.Inbounds = append(s.Inbounds, Inbound{ID: "in2", Enabled: true, CredentialIDs: []string{"bob"}})
	s.Credentials = []Credential{
		{ID: "alice", UserID: "alice", DeviceID: "phone"},
		{ID: "bob", UserID: "bob", DeviceID: "laptop"},
	}
	xray := map[string]bool{"in1": true}
	for _, scope := range []Scope{{UserIDs: []string{"bob"}}, {DeviceIDs: []string{"laptop"}}, {
		UserIDs: []string{"alice"}, DeviceIDs: []string{"laptop"},
	}} {
		s.Policies[0].Scope = scope
		if err := EgressListXrayConflicts(s, true, xray); err != nil {
			t.Fatalf("policy scope %+v does not include in1: %v", scope, err)
		}
	}
	s.Policies[0].Scope = Scope{UserIDs: []string{"alice"}, DeviceIDs: []string{"phone"}}
	if got := conflictsOf(t, EgressListXrayConflicts(s, true, xray)); len(got) != 1 || got[0].InboundID != "in1" {
		t.Fatalf("scoped policy conflict = %+v", got)
	}
}

func TestEgressListXrayConflictsExceptWithNodeList(t *testing.T) {
	s := conflictState()
	s.Policies = nil
	s.Inbounds[0].EgressSourceMode = EgressModeExceptListed
	s.Inbounds[0].EgressSourceList = &EgressList{Suffixes: []string{"openai.com"}}
	s.Network = &Network{OutboundSourceIP: "192.0.2.8", OutboundSourceMode: EgressModeOnlyListed, OutboundSourceList: &EgressList{Domains: []string{"netflix.com"}}}
	xray := map[string]bool{"in1": true}
	got := conflictsOf(t, EgressListXrayConflicts(s, true, xray))
	if !reflect.DeepEqual(got, []EgressListConflict{{InboundID: "in1", PolicyID: "", Class: "domain"}}) {
		t.Fatalf("got %+v", got)
	}
	s.Inbounds[0].EgressSourceMode = EgressModeOnlyListed
	if err := EgressListXrayConflicts(s, true, xray); err != nil {
		t.Fatalf("only_listed: %v", err)
	}
	s.Inbounds[0].EgressSourceMode = EgressModeExceptListed
	s.Network.OutboundSourceList = &EgressList{CIDRs: []string{"1.1.1.1/32"}}
	if err := EgressListXrayConflicts(s, true, xray); err != nil {
		t.Fatalf("different classes: %v", err)
	}
}

func TestEgressListXrayConflictsReportsAll(t *testing.T) {
	s := conflictState()
	s.Policies = []Policy{
		{ID: "p2", Enabled: true, Match: Match{Suffixes: []string{"b.com"}}, Action: Action{Type: "Outbound", TargetID: "direct"}},
		{ID: "p1", Enabled: true, Match: Match{Domains: []string{"a.com"}}, Action: Action{Type: "Direct"}},
	}
	got := conflictsOf(t, EgressListXrayConflicts(s, true, map[string]bool{"in1": true}))
	want := []EgressListConflict{{InboundID: "in1", PolicyID: "p1", Class: "domain"}, {InboundID: "in1", PolicyID: "p2", Class: "domain"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestExtraHostExemptionsListedInbound(t *testing.T) {
	s := State{
		Network:   &Network{HostSourceIPv4: "192.0.2.1"},
		Outbounds: []Outbound{{ID: "direct", Protocol: "direct", Enabled: true}},
		Inbounds: []Inbound{{ID: "in1", Enabled: true, EgressSourceIP: "192.0.2.7", EgressSourceMode: EgressModeOnlyListed,
			EgressSourceList: &EgressList{Domains: []string{"netflix.com"}}}},
	}
	if v4, _ := ExtraHostExemptions(s); len(v4) != 0 {
		t.Fatalf("listed inbound exempted by address: %v", v4)
	}
	s.Inbounds = append(s.Inbounds, Inbound{ID: "in2", Enabled: true, EgressSourceIP: "192.0.2.7"})
	if v4, _ := ExtraHostExemptions(s); !reflect.DeepEqual(v4, []string{"192.0.2.7"}) {
		t.Fatalf("all-mode inbound lost its exemption: %v", v4)
	}
}
