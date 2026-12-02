package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/policy"
	"proxycontrol/internal/panel/subscription"
	"proxycontrol/internal/panel/subscription/rules"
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
	template := rules.Default()
	template.Rules = append([]rules.Rule{{ID: "egress", Type: rules.RuleSet, Payload: rules.ServicePrefix + set.ID, Target: rules.TargetDirect, Enabled: true, Priority: 1}}, template.Rules...)
	if err := rules.Validate(ctx, template, ruleLookup{policies: policies}); !errors.Is(err, node.ErrServicePurposeMismatch) || !strings.Contains(err.Error(), "「出口」") {
		t.Fatalf("client rule purpose error = %v", err)
	}
	if _, err := (serviceRules{policies: policies}).ServiceRule(ctx, "service-netflix"); err != nil {
		t.Fatalf("routing set: %v", err)
	}
}
