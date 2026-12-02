package node

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"proxycontrol/internal/testutil/dbtest"
)

func egressListNode(t *testing.T) (*Repository, Node) {
	t.Helper()
	ctx := context.Background()
	database, err := dbtest.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	r := &Repository{Database: database}
	n, _, _, err := r.CreateEnrollment(ctx, "HK", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE nodes SET capabilities_json=? WHERE id=?`, `{"multiCoreSupported":true,"hostSourceListSupported":true,"cores":[{"name":"xray","egressListSupported":true}]}`, n.ID); err != nil {
		t.Fatal(err)
	}
	return r, n
}

func insertServiceSet(t *testing.T, database *sql.DB, id, purpose string, entries ...string) {
	t.Helper()
	if _, err := database.Exec("INSERT INTO service_sets(id,name,builtin,purpose,version,enabled,description,created_at,updated_at) VALUES(?,?,0,?,1,1,'','t','t')", id, "set "+id, purpose); err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		kind, value, _ := strings.Cut(entry, ":")
		if _, err := database.Exec("INSERT INTO service_set_entries(service_id,kind,value) VALUES(?,?,?)", id, kind, value); err != nil {
			t.Fatal(err)
		}
	}
}

func hostListInput(name string, domains []string, ids ...string) SettingsInput {
	ipv4, mode := "198.51.100.4", "only_listed"
	return SettingsInput{Name: name, Enabled: true, HostSourceIPv4: &ipv4, HostSourceMode: &mode, HostSourceList: &StoredEgressList{Domains: domains, ServiceIDs: ids}}
}

func TestHostListAcceptsExactEgressServiceSet(t *testing.T) {
	r, n := egressListNode(t)
	insertServiceSet(t, r.Database, "exact", ServicePurposeEgressList, "domain:netflix.com", "cidr:192.0.2.0/24")
	if err := r.UpdateSettings(context.Background(), n.ID, hostListInput("HK", nil, "exact")); err != nil {
		t.Fatal(err)
	}
	stored, err := r.Get(context.Background(), n.ID)
	if err != nil || len(stored.HostSourceList.ServiceIDs) != 1 || stored.HostSourceList.ServiceIDs[0] != "exact" {
		t.Fatalf("host list %+v %v", stored.HostSourceList, err)
	}
}

func TestHostListRejectsSuffixServiceSet(t *testing.T) {
	r, n := egressListNode(t)
	insertServiceSet(t, r.Database, "suffix", ServicePurposeEgressList, "domain:netflix.com", "suffix:nflxvideo.net")
	err := r.UpdateSettings(context.Background(), n.ID, hostListInput("HK", nil, "suffix"))
	var settings *SettingsError
	if !errors.As(err, &settings) || !strings.Contains(settings.Message, "set suffix") {
		t.Fatalf("got %v", err)
	}
}

func TestHostListRejectsWildcardDomainServiceSet(t *testing.T) {
	r, n := egressListNode(t)
	insertServiceSet(t, r.Database, "wildcard", ServicePurposeEgressList, "domain:*.example.com")
	err := r.UpdateSettings(context.Background(), n.ID, hostListInput("HK", nil, "wildcard"))
	var settings *SettingsError
	if !errors.As(err, &settings) || !strings.Contains(settings.Message, "set wildcard") {
		t.Fatalf("got %v", err)
	}
}

func TestNormalizeEgressListRejectsInlineWildcardDomain(t *testing.T) {
	_, err := NormalizeEgressList(StoredEgressList{Domains: []string{"*.example.com"}}, "节点出口名单")
	if err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("got %v", err)
	}
}

func TestHostListCountsExpandedEntries(t *testing.T) {
	r, n := egressListNode(t)
	var entries, inline []string
	for i := range 11 {
		entries = append(entries, fmt.Sprintf("cidr:192.0.2.%d/32", i))
	}
	insertServiceSet(t, r.Database, "eleven", ServicePurposeEgressList, entries...)
	input := hostListInput("HK", nil, "eleven")
	for i := range 990 {
		inline = append(inline, fmt.Sprintf("10.0.%d.%d/32", i/250, i%250))
	}
	input.HostSourceList.CIDRs = inline
	err := r.UpdateSettings(context.Background(), n.ID, input)
	var settings *SettingsError
	if !errors.As(err, &settings) || settings.Message != "服务器出站名单（含规则集）不能超过 1000 条" {
		t.Fatalf("got %v", err)
	}
}

func TestCoreListRejectsRoutingServiceSet(t *testing.T) {
	r, n := egressListNode(t)
	insertServiceSet(t, r.Database, "routing", ServicePurposeRouting, "domain:netflix.com")
	ip, mode := "192.0.2.10", "only_listed"
	err := r.UpdateSettings(context.Background(), n.ID, SettingsInput{Name: "HK", Enabled: true, OutboundSourceIP: &ip, OutboundSourceMode: &mode, OutboundSourceList: &StoredEgressList{ServiceIDs: []string{"routing"}}})
	if !errors.Is(err, ErrServicePurposeMismatch) {
		t.Fatalf("got %v", err)
	}
}
