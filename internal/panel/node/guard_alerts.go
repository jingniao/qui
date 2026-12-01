package node

import (
	"fmt"
	"strings"
	"sync"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

// GuardTargetAlertThreshold is the number of consecutive failed upstream probes
// (one per minute on the Agent) after which a Reality handshake target alerts.
const GuardTargetAlertThreshold = 3

// GuardTargetAlerts turns the Nginx guard's upstream probe reports into one alert
// per failure episode: a route alerts when its consecutive failures reach the
// threshold, and again only after a successful probe of that route ended the
// episode, or the node stopped reporting an Nginx core at all.
//
// A route missing from one report does not end its episode: the report is empty
// while the guard restarts, and right after an Agent restart only the routes
// probed so far are listed. The state lives in memory; a panel restart may
// repeat one alert for an ongoing episode.
type GuardTargetAlerts struct {
	mu      sync.Mutex
	alerted map[string]bool
}

// Observe takes one heartbeat's core statuses and returns the alert messages
// to send for this node.
func (g *GuardTargetAlerts) Observe(nodeID string, cores []*pb.CoreStatus) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.alerted == nil {
		g.alerted = map[string]bool{}
	}
	prefix := nodeID + "\x00"
	reported := false
	var messages []string
	for _, status := range cores {
		if status.GetName() != desiredstate.CoreNginx {
			continue
		}
		reported = true
		for _, target := range status.GuardTargets {
			key := prefix + target.ServerName + "\x00" + target.Target
			switch {
			case target.ConsecutiveFailures == 0:
				delete(g.alerted, key)
			case target.ConsecutiveFailures >= GuardTargetAlertThreshold && !g.alerted[key]:
				g.alerted[key] = true
				messages = append(messages, fmt.Sprintf("防偷流量守卫经 %s 访问握手目标 %s 已连续 %d 次失败：%s。该入站的新连接无法握手，请检查握手目标、CDN 和节点 DNS。", target.ServerName, target.Target, target.ConsecutiveFailures, target.LastError))
			}
		}
	}
	if !reported {
		for key := range g.alerted {
			if strings.HasPrefix(key, prefix) {
				delete(g.alerted, key)
			}
		}
	}
	return messages
}
