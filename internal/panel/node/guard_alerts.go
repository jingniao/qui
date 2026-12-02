package node

import (
	"fmt"
	"strings"
	"sync"
	"time"

	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/desiredstate"
)

// GuardTargetAlertThreshold is the number of consecutive failed upstream probes
// (one per minute on the Agent) after which a Reality handshake target alerts.
const GuardTargetAlertThreshold = 3

// GuardTargetAlertInterval is the shortest time between two failure alerts of
// the same route, so a target that keeps failing intermittently does not alert
// on every new failure episode.
const GuardTargetAlertInterval = 24 * time.Hour

// GuardTargetAlerts turns the Nginx guard's upstream probe reports into alerts.
// A failure episode starts when a route's consecutive failures reach the
// threshold and ends with a successful probe of that route, or when the node
// stops reporting an Nginx core at all. An episode alerts only when the route's
// previous failure alert is at least GuardTargetAlertInterval old; an episode
// that alerted sends one recovery notice when it ends with a successful probe.
//
// A route missing from one report does not end its episode: the report is empty
// while the guard restarts, and right after an Agent restart only the routes
// probed so far are listed. The state lives in memory; a panel restart may
// repeat one alert for an ongoing episode.
type GuardTargetAlerts struct {
	// Now is the clock; nil means time.Now.
	Now    func() time.Time
	mu     sync.Mutex
	routes map[string]*guardRouteState
}

type guardRouteState struct {
	episode   bool // consecutive failures reached the threshold
	notified  bool // the current episode sent a failure alert
	lastAlert time.Time
}

// GuardTargetNotice is one message to send: a failure alert, or the recovery
// of a route whose failure was alerted.
type GuardTargetNotice struct {
	Text      string
	Recovered bool
}

// Observe takes one heartbeat's core statuses and returns the messages to send
// for this node, failure alerts and recovery notices alike.
func (g *GuardTargetAlerts) Observe(nodeID string, cores []*pb.CoreStatus) []string {
	notices := g.ObserveWith(nodeID, cores, nil)
	texts := make([]string, len(notices))
	for index, notice := range notices {
		texts[index] = notice.Text
	}
	return texts
}

// GuardTargetDescriber names where a guarded route lives, for example the
// server and the inbounds whose Reality server names include serverName.
type GuardTargetDescriber func(nodeID, serverName string) string

// ObserveWith is Observe with each message prefixed by describe's location
// text, so an Owner can tell which server and inbound the route belongs to.
// describe runs only for a message that is about to be sent.
func (g *GuardTargetAlerts) ObserveWith(nodeID string, cores []*pb.CoreStatus, describe GuardTargetDescriber) []GuardTargetNotice {
	alerts := g.observe(nodeID, cores)
	notices := make([]GuardTargetNotice, len(alerts))
	for index, alert := range alerts {
		text := alert.text
		if describe != nil {
			text = describe(nodeID, alert.serverName) + "：" + text
		}
		notices[index] = GuardTargetNotice{Text: text, Recovered: alert.recovered}
	}
	return notices
}

type guardAlert struct {
	serverName, text string
	recovered        bool
}

func (g *GuardTargetAlerts) observe(nodeID string, cores []*pb.CoreStatus) []guardAlert {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.routes == nil {
		g.routes = map[string]*guardRouteState{}
	}
	now := time.Now
	if g.Now != nil {
		now = g.Now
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
			state := g.routes[key]
			if state == nil {
				state = &guardRouteState{}
				g.routes[key] = state
			}
			switch {
			case target.ConsecutiveFailures == 0:
				if state.episode && state.notified {
					messages = append(messages, guardAlert{serverName: target.ServerName, recovered: true, text: fmt.Sprintf("防偷流量守卫经 %s 访问握手目标 %s 已恢复，最近一次握手耗时 %d 毫秒。", target.ServerName, target.Target, target.LatencyMs)})
				}
				state.episode, state.notified = false, false
			case target.ConsecutiveFailures >= GuardTargetAlertThreshold && !state.episode:
				state.episode = true
				at := now()
				if !state.lastAlert.IsZero() && at.Sub(state.lastAlert) < GuardTargetAlertInterval {
					break
				}
				state.notified, state.lastAlert = true, at
				messages = append(messages, guardAlert{serverName: target.ServerName, text: fmt.Sprintf("防偷流量守卫经 %s 访问握手目标 %s 已连续 %d 次失败：%s。该入站的新连接无法握手，请检查握手目标、CDN 和节点 DNS。同一握手目标 24 小时内只提醒一次，恢复时会再通知。", target.ServerName, target.Target, target.ConsecutiveFailures, describeGuardError(target.LastError))})
			}
		}
	}
	if !reported {
		// Without an Nginx core the node has no guard: its episodes end
		// silently, while the alert times still limit a reinstalled guard.
		for key, state := range g.routes {
			if strings.HasPrefix(key, prefix) {
				state.episode, state.notified = false, false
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
