package server

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"proxycontrol/internal/panel/node"
	"proxycontrol/internal/panel/proxy"
)

// guardInboundPage bounds one page of the inbound scan behind an alert.
const guardInboundPage = 100

// guardTargetDescriber names the server and the inbounds of a failing Nginx
// guard route, so a Reality handshake target alert says which machine and which
// listener it is about: 服务器「名称」的入站「名称」（端口 443）. A lookup that
// fails still lets the alert go out, naming what is known plus the node ID,
// and the failure is logged.
func guardTargetDescriber(nodes *node.Repository, inbounds *proxy.Repository, logger *slog.Logger) node.GuardTargetDescriber {
	return func(nodeID, serverName string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server := "服务器（节点 " + nodeID + "）"
		if n, err := nodes.Get(ctx, nodeID); err != nil {
			logger.Warn("guard alert server name lookup failed", "node", nodeID, "error", err)
		} else if n.Name != "" {
			server = "服务器「" + n.Name + "」"
		}
		names, err := guardInboundNames(ctx, inbounds, nodeID, serverName)
		if err != nil {
			logger.Warn("guard alert inbound lookup failed", "node", nodeID, "server_name", serverName, "error", err)
			return server
		}
		if len(names) == 0 {
			return server
		}
		return server + "的入站" + strings.Join(names, "、")
	}
}

// guardInboundNames lists the enabled Reality inbounds of nodeID whose server
// names include serverName (case-insensitive, as the guard matches the SNI).
func guardInboundNames(ctx context.Context, inbounds *proxy.Repository, nodeID, serverName string) ([]string, error) {
	var names []string
	for page := 1; ; page++ {
		items, total, err := inbounds.Inbounds(ctx, nodeID, page, guardInboundPage, false)
		if err != nil {
			return nil, err
		}
		for _, in := range items {
			if !in.Enabled || in.Settings.Reality == nil {
				continue
			}
			for _, name := range in.Settings.Reality.ServerNames {
				if strings.EqualFold(name, serverName) {
					names = append(names, fmt.Sprintf("「%s」（端口 %d）", in.Name, in.Port))
					break
				}
			}
		}
		if page*guardInboundPage >= total {
			return names, nil
		}
	}
}
