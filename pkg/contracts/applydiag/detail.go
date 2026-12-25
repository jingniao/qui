// Package applydiag describes deployment diagnostics without free-form log text.
package applydiag

type Detail struct {
	Core    string `json:"core,omitempty"`
	Stage   string `json:"stage,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Network string `json:"network,omitempty"`
	Port    uint16 `json:"port,omitempty"`
	Exit    int    `json:"exit,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Section string `json:"section,omitempty"`
	Index   int    `json:"index,omitempty"`
}
