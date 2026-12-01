package desiredstate

// Egress source selection modes carried in Network. Empty means every
// connection uses the configured source address (the v1.7.5 behavior).
const (
	EgressModeAll          = ""
	EgressModeOnlyListed   = "only_listed"
	EgressModeExceptListed = "except_listed"

	MaxHostListEntries = 1000
	MaxHostListDomains = 256
)

// EgressList is the set of destinations a node or host egress source mode
// matches against. Host lists use only Domains and CIDRs; node lists may also
// carry Suffixes, Keywords and expanded native RuleSets.
type EgressList struct {
	Domains  []string  `json:"domains,omitempty"`
	Suffixes []string  `json:"suffixes,omitempty"`
	Keywords []string  `json:"keywords,omitempty"`
	CIDRs    []string  `json:"cidrs,omitempty"`
	RuleSets []RuleSet `json:"rule_sets,omitempty"`
}

// Count returns the number of inline match entries, excluding native rule sets.
func (l EgressList) Count() int {
	return len(l.Domains) + len(l.Suffixes) + len(l.Keywords) + len(l.CIDRs)
}

// Empty reports whether the list carries neither inline entries nor rule sets.
func (l EgressList) Empty() bool {
	return l.Count() == 0 && len(l.RuleSets) == 0
}

func validEgressMode(mode string) bool {
	return mode == EgressModeAll || mode == EgressModeOnlyListed || mode == EgressModeExceptListed
}
