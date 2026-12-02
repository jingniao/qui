package node

import (
	"fmt"
	"strings"

	"proxycontrol/pkg/contracts/desiredstate"
)

// EgressConflictDetail is one Xray egress list conflict with the names and the
// entries of the conflicting class on both sides, ready to be shown.
type EgressConflictDetail struct {
	Conflict    desiredstate.EgressListConflict
	Server      string
	InboundName string
	InboundMode string
	PolicyName  string
	ListItems   []string
	OtherItems  []string
}

const maxConflictItems = 5

// EgressConflictItems lists the entries of one condition class, as written in
// the editors, followed by the referenced rule sets.
func EgressConflictItems(class string, domains, suffixes, keywords, cidrs, sets []string) []string {
	var items []string
	if class == desiredstate.EgressConflictDomain {
		items = append(items, domains...)
		for _, value := range suffixes {
			items = append(items, "suffix:"+value)
		}
		for _, value := range keywords {
			items = append(items, "keyword:"+value)
		}
	} else {
		items = append(items, cidrs...)
	}
	for _, name := range sets {
		items = append(items, "规则集「"+name+"」")
	}
	return items
}

func conflictItemText(items []string) string {
	if len(items) <= maxConflictItems {
		return strings.Join(items, "、")
	}
	return fmt.Sprintf("%s 等 %d 条", strings.Join(items[:maxConflictItems], "、"), len(items)-maxConflictItems)
}

func egressModeText(mode string) string {
	if mode == desiredstate.EgressModeExceptListed {
		return "除了名单里的"
	}
	return "只有名单里的"
}

// EgressConflictError explains every conflict, one paragraph each, as the
// refusal the API returns with code egress_list_xray_conflict.
func EgressConflictError(details []EgressConflictDetail) error {
	paragraphs := make([]string, 0, len(details))
	for _, d := range details {
		location, locationShort := fmt.Sprintf("服务器「%s」的核心出站名单", d.Server), "核心出站名单"
		if d.Conflict.InboundID != "" {
			location, locationShort = fmt.Sprintf("服务器「%s」上节点「%s」的出口名单（%s）", d.Server, d.InboundName, egressModeText(d.InboundMode)), "节点名单"
		}
		other, otherShort := "该服务器的核心出站名单", "核心出站名单"
		if d.Conflict.PolicyID != "" {
			other, otherShort = fmt.Sprintf("分流策略「%s」", d.PolicyName), "策略"
		}
		class := "域名"
		if d.Conflict.Class == desiredstate.EgressConflictIP {
			class = "IP"
		}
		paragraphs = append(paragraphs, fmt.Sprintf("无法发布：%s与%s冲突。\n两者都按%s匹配，Xray 无法同时满足。\n%s：%s\n%s：%s",
			location, other, class, locationShort, conflictItemText(d.ListItems), otherShort, conflictItemText(d.OtherItems)))
	}
	message := strings.Join(paragraphs, "\n\n") + "\n请改为另一类条件、调整策略，或把该节点换到 sing-box 核心。"
	return &CapabilityError{Err: ErrEgressListXrayConflict, Message: message}
}
