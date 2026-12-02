package proxy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"proxycontrol/internal/panel/node"
)

const listCapabilities = `{"coreName":"xray","multiCoreSupported":true,"cores":[{"name":"xray","inboundEgressSourceSupported":true,"inboundEgressListSupported":true}]}`

func listedInboundFixture(t *testing.T) (*fixture, Inbound) {
	t.Helper()
	f := setup(t)
	if _, err := f.service.Repository.Database.Exec("UPDATE nodes SET capabilities_json=? WHERE id=?", listCapabilities, f.nodeA); err != nil {
		t.Fatal(err)
	}
	mode := "only_listed"
	inbound, err := f.service.SaveInbound(context.Background(), "", InboundInput{Name: "Listed", NodeID: f.nodeA, Protocol: "socks5", Listen: "0.0.0.0", Port: 1080, Enabled: true, DefaultOutbound: "direct",
		EgressSourceIP: "192.0.2.7", EgressSourceMode: &mode, EgressSourceList: &node.StoredEgressList{Domains: []string{"Netflix.com"}}})
	if err != nil {
		t.Fatal(err)
	}
	if inbound.EgressSourceMode != "only_listed" || !slices.Equal(inbound.EgressSourceList.Domains, []string{"netflix.com"}) {
		t.Fatalf("stored list %q %+v", inbound.EgressSourceMode, inbound.EgressSourceList)
	}
	return f, inbound
}

func inputOf(inbound Inbound) InboundInput {
	return InboundInput{Name: inbound.Name, NodeID: inbound.NodeID, Protocol: inbound.Protocol, Listen: inbound.Listen, Port: inbound.Port, Enabled: inbound.Enabled, DefaultOutbound: inbound.DefaultOutbound, EgressSourceIP: inbound.EgressSourceIP, Settings: inbound.Settings}
}

func TestSaveInboundClearingEgressIPResetsList(t *testing.T) {
	f, inbound := listedInboundFixture(t)
	input := inputOf(inbound)
	input.EgressSourceIP = ""
	saved, err := f.service.SaveInbound(context.Background(), inbound.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	l := saved.EgressSourceList
	if saved.EgressSourceMode != "" || l.Domains == nil || len(l.Domains)+len(l.Suffixes)+len(l.Keywords)+len(l.CIDRs)+len(l.ServiceIDs) != 0 {
		t.Fatalf("list kept after clearing the IP: %q %+v", saved.EgressSourceMode, l)
	}
	var mode, raw string
	if err := f.service.Repository.Database.QueryRow("SELECT egress_source_mode,egress_source_list_json FROM inbounds WHERE id=?", inbound.ID).Scan(&mode, &raw); err != nil || mode != "all" || raw != "{}" {
		t.Fatalf("stored %q %q %v", mode, raw, err)
	}
}

func TestSaveInboundOmittedListKeepsValue(t *testing.T) {
	f, inbound := listedInboundFixture(t)
	input := inputOf(inbound)
	input.Name = "Renamed"
	saved, err := f.service.SaveInbound(context.Background(), inbound.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if saved.EgressSourceMode != "only_listed" || !slices.Equal(saved.EgressSourceList.Domains, []string{"netflix.com"}) {
		t.Fatalf("omitted list changed: %q %+v", saved.EgressSourceMode, saved.EgressSourceList)
	}
}

func TestSaveInboundRejectsRoutingServiceSet(t *testing.T) {
	f, inbound := listedInboundFixture(t)
	if _, err := f.service.Repository.Database.Exec("INSERT INTO service_sets(id,name,builtin,purpose,version,enabled,description,created_at,updated_at) VALUES('routing','分流',0,'routing',1,1,'','t','t')"); err != nil {
		t.Fatal(err)
	}
	input := inputOf(inbound)
	input.EgressSourceList = &node.StoredEgressList{ServiceIDs: []string{"routing"}}
	if _, err := f.service.SaveInbound(context.Background(), inbound.ID, input); !errors.Is(err, node.ErrServicePurposeMismatch) {
		t.Fatalf("got %v", err)
	}
}

func TestSaveInboundRejectsEmptyList(t *testing.T) {
	f, inbound := listedInboundFixture(t)
	input := inputOf(inbound)
	input.EgressSourceList = &node.StoredEgressList{}
	if _, err := f.service.SaveInbound(context.Background(), inbound.ID, input); err == nil {
		t.Fatal("empty list accepted")
	}
}
