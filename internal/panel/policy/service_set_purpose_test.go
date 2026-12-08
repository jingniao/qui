package policy

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/proxy"
	"proxycontrol/pkg/contracts/desiredstate"
)

func egressSet(t *testing.T, service *Service, name string, input ServiceInput) ServiceSet {
	t.Helper()
	input.Name, input.Enabled, input.Purpose = name, true, node.ServicePurposeEgressList
	set, err := service.Repository.SaveService(context.Background(), "", input)
	if err != nil {
		t.Fatal(err)
	}
	if set.Purpose != node.ServicePurposeEgressList {
		t.Fatalf("purpose %q", set.Purpose)
	}
	return set
}

func TestServicePurposeChangeBlockedWhenReferenced(t *testing.T) {
	service, nodeID, _, _, _ := fixture(t)
	ctx := context.Background()
	set := egressSet(t, service, "流媒体名单", ServiceInput{Domains: []string{"netflix.com"}})
	var inboundID, inboundName string
	if err := service.Repository.Database.QueryRow("SELECT id,name FROM inbounds WHERE node_id=?", nodeID).Scan(&inboundID, &inboundName); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Repository.Database.Exec("UPDATE inbounds SET egress_source_ip='192.0.2.7',egress_source_mode='only_listed',egress_source_list_json=? WHERE id=?", `{"serviceIds":["`+set.ID+`"]}`, inboundID); err != nil {
		t.Fatal(err)
	}
	_, err := service.Repository.SaveService(ctx, set.ID, ServiceInput{Name: set.Name, Purpose: node.ServicePurposeRouting, Enabled: true, Domains: []string{"netflix.com"}})
	var referenced *ServiceReferencedError
	if !errors.As(err, &referenced) || !referenced.PurposeChange {
		t.Fatalf("purpose change of a referenced set: %v", err)
	}
	if len(referenced.References.Inbounds) != 1 || referenced.References.Inbounds[0].ID != inboundID || referenced.References.Inbounds[0].NodeID != nodeID {
		t.Fatalf("references %+v", referenced.References.Inbounds)
	}
	// Omitting the purpose keeps it, and an unchanged purpose may be saved.
	if saved, err := service.Repository.SaveService(ctx, set.ID, ServiceInput{Name: set.Name, Enabled: true, Domains: []string{"netflix.com", "nflxvideo.net"}}); err != nil || saved.Purpose != node.ServicePurposeEgressList {
		t.Fatalf("update keeping purpose: %+v %v", saved.Purpose, err)
	}
	if err := service.Repository.DeleteService(ctx, set.ID); !errors.As(err, &referenced) {
		t.Fatalf("delete of an inbound-referenced set: %v", err)
	}
	if _, err := service.Repository.SaveService(ctx, "service-netflix", ServiceInput{Name: "Netflix", Purpose: node.ServicePurposeEgressList, Enabled: true, Domains: []string{"netflix.com"}}); err == nil {
		t.Fatal("builtin purpose change accepted")
	}
}

func TestPolicyRejectsEgressListServiceSet(t *testing.T) {
	service, _, _, _, _ := fixture(t)
	set := egressSet(t, service, "出口", ServiceInput{Domains: []string{"netflix.com"}})
	_, err := service.Save(context.Background(), "", Input{Name: "uses egress set", Enabled: true, Match: desiredstate.Match{ServiceIDs: []string{set.ID}}, Action: desiredstate.Action{Type: "Block"}})
	if !errors.Is(err, ErrServicePurposeMismatch) {
		t.Fatalf("got %v", err)
	}
}

func TestServicesFilterByPurpose(t *testing.T) {
	service, _, _, _, _ := fixture(t)
	set := egressSet(t, service, "出口", ServiceInput{Domains: []string{"netflix.com"}})
	items, total, err := service.Repository.Services(context.Background(), node.ServicePurposeEgressList, 1, 100)
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != set.ID {
		t.Fatalf("egress view: %d %+v %v", total, items, err)
	}
	items, _, err = service.Repository.Services(context.Background(), node.ServicePurposeRouting, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.ID == set.ID || item.Purpose != node.ServicePurposeRouting {
			t.Fatalf("routing view listed %+v", item)
		}
	}
}

func TestSaveServiceAllowsHostListSuffixEntries(t *testing.T) {
	service, nodeID, _, _, _ := fixture(t)
	ctx := context.Background()
	set := egressSet(t, service, "精确", ServiceInput{Domains: []string{"netflix.com"}})
	if _, err := service.Repository.Database.Exec("UPDATE nodes SET name='HK',host_source_ipv4='198.51.100.4',host_source_mode='only_listed',host_source_list_json=? WHERE id=?", `{"domains":[],"cidrs":[],"serviceIds":["`+set.ID+`"]}`, nodeID); err != nil {
		t.Fatal(err)
	}
	for _, input := range []ServiceInput{
		{Name: set.Name, Enabled: true, Domains: []string{"netflix.com"}, Suffixes: []string{"nflxvideo.net"}},
		{Name: set.Name, Enabled: true, Domains: []string{"*.example.com"}},
	} {
		if _, err := service.Repository.SaveService(ctx, set.ID, input); err != nil {
			t.Fatalf("got %v for %+v", err, input)
		}
	}
}

func TestResolveNetworkExpandsHostList(t *testing.T) {
	service, nodeID, _, _, _ := fixture(t)
	ctx := context.Background()
	set := egressSet(t, service, "精确", ServiceInput{Domains: []string{"netflix.com", "a.com", "*.example.com"}, Suffixes: []string{"nflxvideo.net"}, Keywords: []string{"netflix"}, CIDRs: []string{"192.0.2.0/24"}})
	if _, err := service.Repository.Database.Exec("UPDATE nodes SET host_source_ipv4='198.51.100.4',host_source_mode='only_listed',host_source_list_json=? WHERE id=?", `{"domains":["a.com"],"cidrs":[],"serviceIds":["`+set.ID+`"]}`, nodeID); err != nil {
		t.Fatal(err)
	}
	n, err := service.Nodes.Get(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	network, err := service.ResolveNetwork(ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	if got := network.HostSourceList; !slices.Equal(got.Domains, []string{"a.com", "netflix.com"}) || !slices.Equal(got.CIDRs, []string{"192.0.2.0/24"}) || len(got.Suffixes) != 0 || len(got.Keywords) != 0 {
		t.Fatalf("host list %+v", got)
	}
}

func TestSnapshotExpandsInboundList(t *testing.T) {
	service, nodeID, _, _, _ := fixture(t)
	ctx := context.Background()
	set := egressSet(t, service, "流媒体名单", ServiceInput{Domains: []string{"netflix.com", "nflxvideo.net"}})
	if _, err := service.Repository.Database.Exec("UPDATE inbounds SET egress_source_ip='192.0.2.7',egress_source_mode='except_listed',egress_source_list_json=? WHERE node_id=?", `{"domains":["a.com"],"suffixes":[],"keywords":[],"cidrs":[],"serviceIds":["`+set.ID+`"]}`, nodeID); err != nil {
		t.Fatal(err)
	}
	draft, _, err := (&proxy.Service{Repository: service.Proxies.(*proxy.Repository), Nodes: service.Nodes.(*node.Repository), Networks: service}).InboundDraft(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Inbounds) != 1 || draft.Inbounds[0].EgressSourceMode != "except_listed" || draft.Inbounds[0].EgressSourceList == nil ||
		!slices.Equal(draft.Inbounds[0].EgressSourceList.Domains, []string{"a.com", "netflix.com", "nflxvideo.net"}) {
		t.Fatalf("draft inbound list %+v", draft.Inbounds)
	}
}

func TestResolveInboundEgressListExpandsWildcardRuleSet(t *testing.T) {
	service, nodeID, _, _, _ := fixture(t)
	ctx := context.Background()
	set := egressSet(t, service, "通配符", ServiceInput{Domains: []string{"*.example.com"}})
	server, err := service.Nodes.Get(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := service.ResolveInboundEgressList(ctx, server, node.StoredEgressList{ServiceIDs: []string{set.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(list.Domains, []string{"*.example.com"}) {
		t.Fatalf("expanded domains = %v", list.Domains)
	}
}

func TestDescribeEgressConflictNamesStoredEntries(t *testing.T) {
	service, nodeID, _, _, _ := fixture(t)
	ctx := context.Background()
	set := egressSet(t, service, "流媒体名单", ServiceInput{Domains: []string{"netflix.com"}})
	ipSet := egressSet(t, service, "仅含 IP", ServiceInput{CIDRs: []string{"192.0.2.0/24"}})
	var inboundID string
	if err := service.Repository.Database.QueryRow("SELECT id FROM inbounds WHERE node_id=?", nodeID).Scan(&inboundID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Repository.Database.Exec("UPDATE inbounds SET name='HK-01',egress_source_ip='192.0.2.7',egress_source_mode='only_listed',egress_source_list_json=? WHERE id=?", `{"domains":["openai.com"],"suffixes":[],"keywords":[],"cidrs":[],"serviceIds":["`+ipSet.ID+`","`+set.ID+`"]}`, inboundID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Repository.Database.Exec("UPDATE nodes SET name='HK' WHERE id=?", nodeID); err != nil {
		t.Fatal(err)
	}
	rule, err := service.Save(ctx, "", Input{Name: "Netflix 直连", Enabled: true, Match: desiredstate.Match{Suffixes: []string{"nflxvideo.net"}}, Action: desiredstate.Action{Type: "Direct"}})
	if err != nil {
		t.Fatal(err)
	}
	err = service.DescribeEgressConflict(ctx, nodeID, &desiredstate.EgressListXrayConflictError{Conflicts: []desiredstate.EgressListConflict{{InboundID: inboundID, PolicyID: rule.ID, Class: desiredstate.EgressConflictDomain}}})
	want := "无法发布：服务器「HK」上节点「HK-01」的出口名单（只有名单里的）与分流策略「Netflix 直连」冲突。\n两者都按域名匹配，Xray 无法同时满足。\n节点名单：openai.com、规则集「流媒体名单」\n策略：suffix:nflxvideo.net\n"
	if !errors.Is(err, node.ErrEgressListXrayConflict) || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("got %q", err)
	}
}
