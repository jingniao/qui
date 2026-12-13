package portal

import (
	"context"
	"encoding/json"
	"testing"

	"proxycontrol/internal/panel/subscription"
)

func TestPortalEndpointStatus(t *testing.T) {
	items, err := (&Service{}).candidateNodes(context.Background(), []subscription.Candidate{{Ref: "import:one", Name: "HK", Protocol: "trojan", OriginKind: "import"}, {Ref: "import:two", Name: "HK", Protocol: "vless", OriginKind: "import"}})
	if err != nil || len(items) != 2 || items[0].ID == items[1].ID || items[0].Online || items[0].Status != "unknown" || items[1].Protocols[0] != "vless" {
		t.Fatal(items, err)
	}
	for _, status := range []string{"online", "degraded", "core_error", "error", "reconnecting", "offline", "pending", "maintenance", "disabled", "deleted"} {
		online := status == "online" || status == "degraded" || status == "core_error"
		if got := displayOnline(status); got != online {
			t.Fatalf("%s: online = %v, want %v", status, got, online)
		}
		raw, err := json.Marshal(Node{Status: status, Online: displayOnline(status), Protocols: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["status"] != status || fields["online"] != online {
			t.Fatalf("%s: portal status contract = %s", status, raw)
		}
	}
}
