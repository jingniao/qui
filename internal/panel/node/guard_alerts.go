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
	return g.ObserveWith(nodeID, cores, nil)
}

// GuardTargetDescriber names where a guarded route lives, for example the
// server and the inbounds whose Reality server names include serverName.
type GuardTargetDescriber func(nodeID, serverName string) string

// ObserveWith is Observe with each alert prefixed by describe's location text,
// so an Owner can tell which server and inbound the failing route belongs to.
// describe runs only for an alert that is about to be sent.
func (g *GuardTargetAlerts) ObserveWith(nodeID string, cores []*pb.CoreStatus, describe GuardTargetDescriber) []string {
	messages := g.observe(nodeID, cores)
	if describe != nil {
		for index := range messages {
			messages[index].text = describe(nodeID, messages[index].serverName) + "：" + messages[index].text
		}
	}
	return texts(messages)
}

type guardAlert struct{ serverName, text string }

func texts(alerts []guardAlert) []string {
	result := make([]string, len(alerts))
	for index, alert := range alerts {
		result[index] = alert.text
	}
	return result
}

func (g *GuardTargetAlerts) observe(nodeID string, cores []*pb.CoreStatus) []guardAlert {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.alerted == nil {
		g.alerted = map[string]bool{}
	}
	prefix := nodeID + "\x00"
	reported := false
	var messages []guardAlert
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
				messages = append(messages, guardAlert{serverName: target.ServerName, text: fmt.Sprintf("防偷流量守卫经 %s 访问握手目标 %s 已连续 %d 次失败：%s。该入站的新连接无法握手，请检查握手目标、CDN 和节点 DNS。", target.ServerName, target.Target, target.ConsecutiveFailures, describeGuardError(target.LastError))})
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

// describeGuardError states the Agent's probe error (Go network and TLS error
// text) in Chinese for the common cases and keeps the original text in
// parentheses; an unrecognized error is shown as reported.
func describeGuardError(raw string) string {
	var reason string
	switch {
	case strings.Contains(raw, "context deadline exceeded") || strings.Contains(raw, "i/o timeout"):
		reason = "握手超时，握手目标没有在限定时间内完成 TLS 握手"
	case strings.Contains(raw, "connection refused"):
		reason = "连接被拒绝"
	case strings.Contains(raw, "connection reset") || raw == "EOF" || strings.HasSuffix(raw, ": EOF"):
		reason = "连接被中途断开"
	case strings.Contains(raw, "unsupported protocol version") || strings.Contains(raw, "protocol version not supported"):
		reason = "握手目标不支持 TLS 1.3"
	case strings.Contains(raw, "remote error: tls:"):
		reason = "握手目标返回 TLS 错误"
	case strings.Contains(raw, "no such host"):
		reason = "域名解析失败"
	default:
		return raw
	}
	return reason + "（" + raw + "）"
}
