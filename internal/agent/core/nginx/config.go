// Package nginx runs the qui-built static Nginx as the Reality SNI guard core.
// The guard owns no inbound: it listens on one private loopback port, reads the
// SNI of each ClientHello without decrypting it (stream ssl_preread), passes the
// connection unchanged to the Reality handshake target when the name is on the
// whitelist, and answers every other name with a TLS alert from a local reject
// listener. The user cores point their guarded Reality inbounds at this port.
package nginx

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path"
	"strings"

	"proxycontrol/pkg/contracts/desiredstate"
)

const (
	// CoreName is the component and adapter name of this core kind.
	CoreName = desiredstate.CoreNginx
	// ConfigFile is the live configuration inside the runtime directory.
	ConfigFile = "nginx.conf"
	// RejectSocket is the local TLS listener every non-whitelisted SNI is sent
	// to. It lives in the 0700 runtime directory, so it adds no port.
	RejectSocket = "reject.sock"
	// PIDFile is Nginx's own pid file; the Agent tracks the child itself.
	PIDFile = "nginx.pid"
	// ResolvConf is where the node's resolvers are read from. The upstream is a
	// domain name resolved at run time, so the guard needs a resolver and never
	// falls back to a public one.
	ResolvConf = "/etc/resolv.conf"
)

// RenderConfig is the whole nginx.conf of one guard (slash paths: the guard runs
// on Linux only). It is a pure function of
// its inputs so the exact text can be tested; the adapter stores the result as
// the revision's native configuration, so a rollback replays the same text.
//
// Timeouts and buffers: a Reality client sends its ClientHello at once, so the
// preread window is 5 s instead of Nginx's 30 s; 16 KiB holds a post-quantum
// ClientHello split over several segments; a CDN edge that does not accept a
// TCP connection within 5 s is reported by the upstream probe rather than
// waited on for Nginx's default 60 s.
//
// master_process is off: the Agent supervises, stops and hands over exactly one
// child process. With a master and workers, killing the tracked pid would leave
// workers holding the listener.
//
// error_log is crit: at error or warn, every connection the guard cannot pass on
// (target refused, timed out or unresolved) adds a line, and the file is only
// cleared when the guard starts, so an outage or a client hammering a
// whitelisted name would grow it without bound. Those failures are measured by
// the upstream probe and alerted by the panel instead; startup failures (emerg)
// and resource exhaustion (crit, alert) are still written.
func RenderConfig(routes []desiredstate.GuardRoute, port int, runtimeDir string, resolvConf []byte) ([]byte, error) {
	if len(routes) == 0 {
		return nil, errors.New("nginx guard requires at least one route")
	}
	if port < 1 || port > 65535 {
		return nil, errors.New("nginx guard requires its private port")
	}
	if !path.IsAbs(runtimeDir) {
		return nil, errors.New("nginx guard requires an absolute runtime directory")
	}
	resolvers, err := parseResolvers(resolvConf)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("# Rendered by proxy-agent: Reality SNI guard. Do not edit.\n")
	b.WriteString("daemon off;\nmaster_process off;\n")
	fmt.Fprintf(&b, "pid %s;\n", path.Join(runtimeDir, PIDFile))
	b.WriteString("error_log stderr crit;\n")
	b.WriteString("events {\n    worker_connections 4096;\n}\n")
	b.WriteString("stream {\n    access_log off;\n")
	fmt.Fprintf(&b, "    resolver %s valid=60s;\n", strings.Join(resolvers, " "))
	b.WriteString("    resolver_timeout 5s;\n    preread_buffer_size 16k;\n    preread_timeout 5s;\n    proxy_connect_timeout 5s;\n")
	b.WriteString("    map $ssl_preread_server_name $guard_upstream {\n")
	for _, route := range routes {
		fmt.Fprintf(&b, "        %s %s;\n", mapKey(route.ServerName), route.Target)
	}
	fmt.Fprintf(&b, "        default unix:%s;\n    }\n", path.Join(runtimeDir, RejectSocket))
	fmt.Fprintf(&b, "    server {\n        listen 127.0.0.1:%d;\n        ssl_preread on;\n        proxy_pass $guard_upstream;\n    }\n", port)
	fmt.Fprintf(&b, "    server {\n        listen unix:%s ssl;\n        ssl_reject_handshake on;\n    }\n}\n", path.Join(runtimeDir, RejectSocket))
	return []byte(b.String()), nil
}

// mapKeywords are the parameter names of an Nginx map block. A source value
// spelled like one of them must start with a backslash, or Nginx reads it as
// that parameter (a server name "default" would replace the reject route).
var mapKeywords = map[string]bool{"default": true, "hostnames": true, "include": true, "volatile": true}

// mapKey is the map source value of one whitelisted server name.
func mapKey(name string) string {
	if mapKeywords[name] {
		return `\` + name
	}
	return name
}

// parseResolvers reads the nameserver lines of resolv.conf in Nginx's resolver
// syntax: IPv6 literals in brackets. A file without a usable nameserver is an
// error, never a silent public resolver.
func parseResolvers(data []byte) ([]string, error) {
	var resolvers []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		address, err := netip.ParseAddr(fields[1])
		if err != nil || address.Zone() != "" {
			continue
		}
		if address.Is6() && !address.Is4In6() {
			resolvers = append(resolvers, "["+address.String()+"]")
		} else {
			resolvers = append(resolvers, address.Unmap().String())
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(resolvers) == 0 {
		return nil, errors.New("nginx guard needs a nameserver in " + ResolvConf)
	}
	return resolvers, nil
}

// guardAddress is the loopback address of the guard listener.
func guardAddress(port int) string { return net.JoinHostPort("127.0.0.1", fmt.Sprint(port)) }
