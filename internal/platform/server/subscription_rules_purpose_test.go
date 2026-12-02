package server

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/policy"
	"proxycontrol/internal/panel/subscription"
	"proxycontrol/internal/testutil/dbtest"
)

func TestRuleProviderHidesEgressListSet(t *testing.T) {
	ctx := context.Background()
	database, err := dbtest.Open(ctx, filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	policies := &policy.Repository{Database: database}
	set, err := policies.SaveService(ctx, "", policy.ServiceInput{Name: "出口", Purpose: node.ServicePurposeEgressList, Enabled: true, Domains: []string{"netflix.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (serviceRules{policies: policies}).ServiceRule(ctx, set.ID); !errors.Is(err, subscription.ErrServiceRuleNotFound) {
		t.Fatalf("egress list set served as a rule provider: %v", err)
	}
	if (ruleLookup{policies: policies}).ServiceSetExists(ctx, set.ID, true) {
		t.Fatal("egress list set accepted by a client rule")
	}
	if _, err := (serviceRules{policies: policies}).ServiceRule(ctx, "service-netflix"); err != nil {
		t.Fatalf("routing set: %v", err)
	}
}
