package nginx

import (
	"strings"
	"testing"

	"proxycontrol/pkg/contracts/desiredstate"
)

var testResolvConf = []byte("# generated\nsearch example.internal\nnameserver 192.0.2.53\n")

func TestRenderMapsWhitelistOnly(t *testing.T) {
	routes := []desiredstate.GuardRoute{{ServerName: "a.example.com", Target: "a.example.com:443"}}
	data, err := RenderConfig(routes, 40001, "/run/agent/nginx", testResolvConf)
	if err != nil {
		t.Fatal(err)
	}
	config := string(data)
	for _, want := range []string{
		"listen 127.0.0.1:40001;",
		"ssl_preread on;",
		"proxy_pass $guard_upstream;",
		"map $ssl_preread_server_name $guard_upstream {",
		"a.example.com a.example.com:443;",
		"default unix:/run/agent/nginx/reject.sock;",
	} {
		if !strings.Contains(config, want) {
			t.Fatalf("config lacks %q:\n%s", want, config)
		}
	}
	if strings.Contains(config, "0.0.0.0") || strings.Contains(config, "listen [") {
		t.Fatalf("guard listens beyond 127.0.0.1:\n%s", config)
	}
	if _, err := RenderConfig(nil, 40001, "/run/agent/nginx", testResolvConf); err == nil {
		t.Fatal("rendered a guard without routes")
	}
	if _, err := RenderConfig(routes, 0, "/run/agent/nginx", testResolvConf); err == nil {
		t.Fatal("rendered a guard without a port")
	}
	// A server name spelled like a map parameter is escaped, so it stays a
	// whitelist entry and the reject route stays the default.
	data, err = RenderConfig([]desiredstate.GuardRoute{{ServerName: "default", Target: "a.example.com:443"}}, 40001, "/run/agent/nginx", testResolvConf)
	if err != nil {
		t.Fatal(err)
	}
	if config := string(data); !strings.Contains(config, "        \\default a.example.com:443;\n") || !strings.Contains(config, "        default unix:/run/agent/nginx/reject.sock;\n") {
		t.Fatalf("map keyword not escaped:\n%s", config)
	}
}

func TestRenderResolverFromResolvConf(t *testing.T) {
	routes := []desiredstate.GuardRoute{{ServerName: "a.example.com", Target: "a.example.com:443"}}
	for _, item := range []struct{ conf, want string }{
		{"nameserver 127.0.0.53\noptions edns0\n", "resolver 127.0.0.53 valid=60s;"},
		{"nameserver 2606:4700:4700::1111\n", "resolver [2606:4700:4700::1111] valid=60s;"},
		{"nameserver 192.0.2.1\n; comment\nnameserver 2001:db8::53\n", "resolver 192.0.2.1 [2001:db8::53] valid=60s;"},
	} {
		data, err := RenderConfig(routes, 40001, "/run/agent/nginx", []byte(item.conf))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), item.want) {
			t.Fatalf("%q: config lacks %q:\n%s", item.conf, item.want, data)
		}
	}
	for _, conf := range []string{"", "search example.com\n", "nameserver not-an-address\n"} {
		if _, err := RenderConfig(routes, 40001, "/run/agent/nginx", []byte(conf)); err == nil {
			t.Fatalf("%q: rendered without a usable nameserver", conf)
		}
	}
}

func TestRenderDisablesAccessLog(t *testing.T) {
	routes := []desiredstate.GuardRoute{{ServerName: "a.example.com", Target: "a.example.com:443"}}
	data, err := RenderConfig(routes, 40001, "/run/agent/nginx", testResolvConf)
	if err != nil {
		t.Fatal(err)
	}
	config := string(data)
	for _, want := range []string{"access_log off;", "daemon off;", "master_process off;", "pid /run/agent/nginx/nginx.pid;", "error_log stderr crit;"} {
		if !strings.Contains(config, want) {
			t.Fatalf("config lacks %q:\n%s", want, config)
		}
	}
}

func TestRenderRejectListener(t *testing.T) {
	routes := []desiredstate.GuardRoute{{ServerName: "a.example.com", Target: "a.example.com:443"}}
	data, err := RenderConfig(routes, 40001, "/run/agent/nginx", testResolvConf)
	if err != nil {
		t.Fatal(err)
	}
	config := string(data)
	reject := strings.Index(config, "listen unix:/run/agent/nginx/reject.sock ssl;")
	if reject < 0 || !strings.Contains(config[reject:], "ssl_reject_handshake on;") {
		t.Fatalf("reject listener missing or not rejecting:\n%s", config)
	}
}
