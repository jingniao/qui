package clash

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"proxycontrol/internal/panel/subscription/format"
	"proxycontrol/internal/panel/subscription/rules"
)

func TestDNSExtrasByDialect(t *testing.T) {
	dns := rules.RecommendedDNS()
	dns.FallbackFilter = &rules.FallbackFilter{GeoIP: true, GeoIPCode: "CN", IPCIDR: []string{"240.0.0.0/4"}, Domain: []string{"+.google.com"}}
	for _, dialect := range []capabilities{meta, legacy} {
		t.Run(dialect.id, func(t *testing.T) {
			resolved := rules.Expand(rules.Template{DNS: dns}, nil)
			out, err := render(dialect, format.Profile{Rules: &resolved})
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				DNS map[string]any `yaml:"dns"`
			}
			if err := yaml.Unmarshal(out.Body, &doc); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{
				"default-nameserver":      dns.DefaultNameservers,
				"proxy-server-nameserver": dns.ProxyServerNameservers,
				"fake-ip-filter":          dns.FakeIPFilter,
				"fallback-filter":         map[string]any{"geoip": true, "geoip-code": "CN", "ipcidr": dns.FallbackFilter.IPCIDR, "domain": dns.FallbackFilter.Domain},
			}
			for key, value := range want {
				if dialect.id == legacy.id {
					if _, ok := doc.DNS[key]; ok {
						t.Errorf("legacy contains %s", key)
					}
					continue
				}
				encoded, err := yaml.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var normalized any
				if err := yaml.Unmarshal(encoded, &normalized); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(doc.DNS[key], normalized) {
					t.Errorf("%s = %#v, want %#v", key, doc.DNS[key], normalized)
				}
			}
		})
	}
}

func TestOldDNSOmitsExtras(t *testing.T) {
	resolved := rules.Expand(rules.Template{DNS: rules.DNS{Enable: true, EnhancedMode: "fake-ip", Nameservers: []string{"223.5.5.5"}, Fallback: []string{"1.1.1.1"}}}, nil)
	out, err := (Meta{}).Render(format.Profile{Rules: &resolved})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"default-nameserver:", "proxy-server-nameserver:", "fake-ip-filter:", "fallback-filter:"} {
		if strings.Contains(string(out.Body), key) {
			t.Errorf("old DNS contains %s", key)
		}
	}
}

func TestBlockChinaPresetDNSExport(t *testing.T) {
	count := 0
	for _, preset := range rules.Presets() {
		if !strings.HasPrefix(preset.ID, "meta-") {
			continue
		}
		count++
		resolved := rules.Expand(preset.Template, nil)
		out, err := (Meta{}).Render(format.Profile{Rules: &resolved})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out.Body), "fallback:") || !strings.Contains(string(out.Body), "default-nameserver:") {
			t.Errorf("%s DNS: %s", preset.ID, out.Body)
		}
	}
	if count != 3 {
		t.Fatalf("tested %d presets", count)
	}
}

func TestPersonalDNSRouting(t *testing.T) {
	dns := rules.PersonalDNS()
	resolved := rules.Expand(rules.Template{DNS: dns}, nil)
	for _, dialect := range []capabilities{meta, legacy} {
		out, err := render(dialect, format.Profile{Rules: &resolved})
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			DNS map[string]any `yaml:"dns"`
		}
		if err = yaml.Unmarshal(out.Body, &doc); err != nil {
			t.Fatal(err)
		}
		if dialect.id != meta.id {
			if doc.DNS["nameserver-policy"] != nil || doc.DNS["respect-rules"] != nil || doc.DNS["direct-nameserver"] != nil {
				t.Fatal("legacy DNS gained Mihomo keys")
			}
			continue
		}
		if doc.DNS["respect-rules"] != true || doc.DNS["fallback"] != nil || doc.DNS["enhanced-mode"] != "fake-ip" {
			t.Fatal(doc.DNS)
		}
		for key, want := range map[string][]any{
			"nameserver":              {"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"},
			"proxy-server-nameserver": {"https://223.5.5.5/dns-query"},
			"direct-nameserver":       {"https://223.5.5.5/dns-query"},
		} {
			if !reflect.DeepEqual(doc.DNS[key], want) {
				t.Errorf("%s: %v", key, doc.DNS[key])
			}
		}
	}
}

func TestSplitDNSExport(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		domestic bool
		key      string
	}{
		{"smart", false, "geosite:cn"}, {"smart", true, "geosite:geolocation-!cn"}, {"remote", false, ""}, {"", false, ""},
	} {
		dns := rules.PersonalDNS()
		dns.SplitMode, dns.DomesticDefault = tc.mode, tc.domestic
		r := rules.Expand(rules.Template{DNS: dns}, nil)
		out, err := render(meta, format.Profile{Rules: &r})
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			DNS dnsSection `yaml:"dns"`
		}
		if err = yaml.Unmarshal(out.Body, &doc); err != nil {
			t.Fatal(err)
		}
		got := doc.DNS
		base, selected := dns.Nameservers, dns.DirectNameservers
		if tc.domestic {
			base, selected = selected, base
		}
		if !reflect.DeepEqual(got.Nameserver, base) || (tc.key != "" && !reflect.DeepEqual(got.NameserverPolicy[tc.key], selected)) || (tc.key == "" && len(got.NameserverPolicy) > 0) || (tc.mode == "remote" && len(got.DirectNameserver) > 0) {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
}
