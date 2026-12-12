package rules

import (
	"errors"
	"testing"
)

func TestPersonalDeviceRules(t *testing.T) {
	lib := PersonalLibrary{Sets: []PersonalSet{{ID: "sites", Name: "Sites", Lines: "example.org\nDOMAIN,www.example.com"}}}
	allowed := map[string]bool{}
	for _, id := range []string{"phone", "desktop"} {
		key := MemberEndpoint + id
		allowed[key] = true
		template := Default()
		template.Rules = append([]Rule{{ID: "private", Enabled: true, Type: RuleSet, Payload: "personal:sites", Target: "DIRECT"}}, template.Rules...)
		lib.Profiles = append(lib.Profiles, PersonalProfile{ID: id, Name: id, Endpoints: []string{key}, Template: template})
	}
	if err := lib.Validate(t.Context(), nil, allowed); err != nil {
		t.Fatal(err)
	}
	for _, p := range lib.Profiles {
		got, err := lib.Resolve(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.PersonalEndpoints) != 1 || got.PersonalEndpoints[0] != MemberEndpoint+p.ID || got.Rules[0].Type != RuleDomainSuffix || got.Rules[1].Payload != "www.example.com" || got.Rules[1].Target != "DIRECT" || p.Template.Rules[0].Payload != "personal:sites" {
			t.Fatalf("unexpected expansion for %s", p.ID)
		}
	}
	if _, err := lib.Resolve("missing"); !errors.Is(err, ErrPersonalMissing) {
		t.Fatal(err)
	}
	delete(allowed, MemberEndpoint+"phone")
	if lib.Validate(t.Context(), nil, allowed) == nil {
		t.Fatal("accepted unauthorized endpoint")
	}
	lib.Sets[0].Lines = "RULE-SET,personal:sites"
	if _, err := lib.Resolve("desktop"); err == nil {
		t.Fatal("accepted nested set")
	}
}
