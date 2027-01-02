package compile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/metacubex/mihomo/config"
	// config links to a function that only this package defines.
	_ "github.com/metacubex/mihomo/hub/executor"
	"gopkg.in/yaml.v3"

	"github.com/flint-proxy/flint/internal/ingest"
	"github.com/flint-proxy/flint/internal/policy"
)

func server(t *testing.T) ingest.Server {
	t.Helper()
	s, err := ingest.FromThrone(`{"type":"hysteria2","tag":"nl-hy2","server":"a.example","server_port":443,"password":"pw",
	  "tls":{"enabled":true,"server_name":"a.example","alpn":["h3"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The compiled config has to be one the core itself accepts, with the policy's
// PROXY bound to the selected server.
func TestCoreAcceptsTheConfig(t *testing.T) {
	for _, name := range policy.BuiltinNames() {
		pol, _ := policy.Builtin(name)
		raw, err := Config(Input{Server: server(t), Policy: pol, LocalPort: 17890})
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := config.Parse(raw)
		if err != nil {
			t.Fatalf("policy %s: the core refused the config: %v\n%s", name, err, raw)
		}
		group, ok := parsed.Proxies[policy.Proxy]
		if !ok {
			t.Fatalf("policy %s: the config has no PROXY group", name)
		}
		if described, _ := group.MarshalJSON(); !strings.Contains(string(described), `"now":"nl-hy2"`) {
			t.Fatalf("policy %s: PROXY does not lead to the server: %s", name, described)
		}
		if len(parsed.Rules) != len(pol.Rules) {
			t.Fatalf("policy %s: %d rules in, %d in the core", name, len(pol.Rules), len(parsed.Rules))
		}
		if parsed.General.MixedPort != 17890 || parsed.General.BindAddress != "127.0.0.1" || parsed.General.AllowLan {
			t.Fatalf("policy %s: the test listener is not loopback-only", name)
		}
	}
}

func TestReservedNamesAndMissingChoice(t *testing.T) {
	pol, _ := policy.Builtin("all")
	s := server(t)
	s.Name = "DIRECT"
	if _, err := Config(Input{Server: s, Policy: pol, LocalPort: 17890}); err == nil || !strings.Contains(err.Error(), "cannot be named") {
		t.Fatalf("got %v", err)
	}
	if _, err := Config(Input{Policy: pol}); err == nil {
		t.Fatal("a config without a server must be refused")
	}
	if _, err := Config(Input{Server: server(t)}); err == nil {
		t.Fatal("a config without a policy must be refused")
	}
}

func TestCoreAcceptsTheTUNConfig(t *testing.T) {
	pol, _ := policy.Builtin("lan-direct")
	for _, os := range []string{"darwin", "windows", "linux"} {
		raw, err := Config(Input{Server: server(t), Policy: pol, TUN: true, OS: os})
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := config.Parse(raw)
		if err != nil {
			t.Fatalf("%s: the core refused the config: %v\n%s", os, err, raw)
		}
		tun := parsed.General.Tun
		if !tun.Enable || !tun.AutoRoute || !tun.AutoDetectInterface || len(tun.DNSHijack) != 2 {
			t.Fatalf("%s: TUN is not set up to capture: %+v", os, tun)
		}
		if native := tun.DNSMode == "native"; native != (os == "darwin") {
			t.Fatalf("%s: dns-mode is %q", os, tun.DNSMode)
		}
		linux := os == "linux"
		windows := os == "windows"
		wantDevice := ""
		if linux {
			wantDevice = LinuxDevice
		} else if windows {
			wantDevice = WindowsDevice
		}
		if tun.Device != wantDevice || (tun.IPRoute2TableIndex == LinuxRouteTable) != linux || (tun.IPRoute2RuleIndex == LinuxRuleIndex) != linux {
			t.Fatalf("%s: unexpected device or Linux routing rules: %+v", os, tun)
		}
		if parsed.General.MixedPort != 0 || parsed.General.IPv6 || !parsed.DNS.Enable {
			t.Fatalf("%s: a TUN config opens no local port, keeps IPv6 off and runs DNS", os)
		}
	}
}

func TestAConfigMustCaptureSomething(t *testing.T) {
	pol, _ := policy.Builtin("all")
	if _, err := Config(Input{Server: server(t), Policy: pol}); err == nil {
		t.Fatal("a config with neither TUN nor a local port must be refused")
	}
}

func TestListRulesBecomeRuleSets(t *testing.T) {
	pol, err := policy.Parse("mine", "GEOSITE,category-ru,DIRECT\nGEOIP,ru,DIRECT\nDOMAIN,a.example,REJECT\nMATCH,PROXY\n")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Config(Input{Server: server(t), Policy: pol, TUN: true, OS: "darwin"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"RULE-SET,geosite-category-ru,DIRECT",
		"RULE-SET,geoip-ru,DIRECT,no-resolve",
		"geo/geosite/category-ru.mrs",
		"geo/geoip/ru.mrs",
		"./ruleset/geosite-category-ru.mrs",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the config lacks %q", want)
		}
	}
	parsed, err := config.Parse(raw)
	if err != nil {
		t.Fatalf("the core refused the config: %v", err)
	}
	if len(parsed.RuleProviders) != 2 || len(parsed.Rules) != 4 {
		t.Fatalf("got %d providers and %d rules", len(parsed.RuleProviders), len(parsed.Rules))
	}
}

// Under the tunnel the system resolver is the core itself: direct names and
// the server's own name must go to the network's resolvers instead.
func TestDirectNamesUseTheNetworkResolvers(t *testing.T) {
	pol, _ := policy.Builtin("ru-direct")
	raw, err := Config(Input{Server: server(t), Policy: pol, TUN: true, OS: "darwin", DirectDNS: []string{"192.168.1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "system://") {
		t.Fatal("a TUN config must not ask the system resolver")
	}
	parsed, err := config.Parse(raw)
	if err != nil {
		t.Fatalf("the core refused the config: %v", err)
	}
	for name, servers := range map[string]int{"direct": len(parsed.DNS.DirectNameServer), "proxy-server": len(parsed.DNS.ProxyServerNameserver)} {
		if servers != 2 {
			t.Errorf("%s resolvers: got %d, want the network's and the public fallback", name, servers)
		}
	}
	if parsed.DNS.DirectNameServer[0].Addr != "192.168.1.1:53" {
		t.Errorf("the network's resolver must come first, got %q", parsed.DNS.DirectNameServer[0].Addr)
	}
}

// Sharing the tunnel makes the device smaller, and only the device.
func TestASharedTunnelHasASmallerMTU(t *testing.T) {
	for _, c := range []struct {
		tun, share, mtu bool
	}{
		{tun: true, share: true, mtu: true},
		{tun: true},
		{share: true},
		{},
	} {
		in := Input{
			Server: ingest.Server{Name: "s", Proxy: map[string]any{"type": "hysteria2", "server": "a.example", "port": 443, "password": "pw"}},
			Policy: policy.Policy{Name: "all", Rules: []string{"MATCH,PROXY"}},
			TUN:    c.tun, Share: c.share, OS: "darwin",
		}
		if !c.tun {
			in.LocalPort = 7890
		}
		raw, err := Config(in)
		if err != nil {
			t.Fatal(err)
		}
		var parsed struct {
			TUN map[string]any `yaml:"tun"`
		}
		if err := yaml.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		mtu, has := parsed.TUN["mtu"]
		if has != c.mtu || (c.mtu && mtu != 1380) {
			t.Errorf("tun %v, share %v: mtu %v (%v)\n%s", c.tun, c.share, mtu, has, raw)
		}
		if c.mtu {
			if _, err := config.Parse(raw); err != nil {
				t.Errorf("the core refused the shared config: %v", err)
			}
		}
	}
}

func TestLANAuthAndDNS(t *testing.T) {
	in := Input{
		Server: ingest.Server{Name: "s", Proxy: map[string]any{"type": "hysteria2", "server": "a.example", "port": 443, "password": "pw"}},
		Policy: policy.Policy{Name: "all", Rules: []string{"MATCH,PROXY"}},
		TUN:    true, LocalPort: 7890, OS: "darwin",
	}
	raw, err := Config(in)
	if err != nil {
		t.Fatal(err)
	}
	if text := string(raw); !strings.Contains(text, "allow-lan: false") || !strings.Contains(text, "bind-address: 127.0.0.1") ||
		strings.Contains(text, "authentication") || !strings.Contains(text, DefaultDNS) {
		t.Fatalf("a plain setup stays on loopback, with no login:\n%s", text)
	}
	in.LAN, in.Auth, in.RemoteDNS = true, "tv:secret!", "tls://dns.example"
	if raw, err = Config(in); err != nil {
		t.Fatal(err)
	}
	if text := string(raw); !strings.Contains(text, "allow-lan: true") || !strings.Contains(text, "bind-address: '*'") ||
		!strings.Contains(text, "tv:secret!") || !strings.Contains(text, "127.0.0.1/8") || !strings.Contains(text, "- tls://dns.example") {
		t.Fatalf("got:\n%s", text)
	}
	for _, bad := range []string{"nopassword", "a b:c", "user:", ":pw", "юзер:pw"} {
		in.Auth = bad
		if _, err := Config(in); err == nil {
			t.Errorf("login %q must be refused", bad)
		}
	}
	in.Auth = ""
	for _, bad := range []string{"udp://1.1.1.1", "https://", "https://x/y z", "system", "https://u:p@dns.example/q"} {
		in.RemoteDNS = bad
		if _, err := Config(in); err == nil {
			t.Errorf("resolver %q must be refused", bad)
		}
	}
	for _, good := range []string{"1.1.1.1", "2606:4700:4700::1111", "https://dns.example/dns-query", "tls://dns.example:853"} {
		if err := CheckDNS(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

// Numbers in Server.Proxy become float64 after json.Unmarshal (state.json and
// helper JSON RPC). Config must write them as plain integers, never 1e+06.
func TestJSONRoundTripIntegersNotScientific(t *testing.T) {
	srv := ingest.Server{
		Name: "xhttp-node",
		Proxy: map[string]any{
			"type":            "vless",
			"server":          "a.example",
			"port":            443,
			"uuid":            "11111111-2222-3333-4444-555555555555",
			"network":         "xhttp",
			"packet-encoding": "xudp",
			"xhttp-opts": map[string]any{
				"path":                   "/",
				"mode":                   "packet-up",
				"sc-max-each-post-bytes": 1000000,
				"reuse-settings": map[string]any{
					"h-keep-alive-period": 0,
					"max-connections":     10000000,
				},
			},
		},
	}
	rawJSON, err := json.Marshal(srv)
	if err != nil {
		t.Fatal(err)
	}
	var loaded ingest.Server
	if err := json.Unmarshal(rawJSON, &loaded); err != nil {
		t.Fatal(err)
	}
	pol, _ := policy.Builtin("all")
	rawYAML, err := Config(Input{Server: loaded, Policy: pol, LocalPort: 7890})
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawYAML)
	if strings.Contains(text, "1e+") || strings.Contains(text, "1E+") {
		t.Fatalf("scientific notation in compiled YAML:\n%s", text)
	}
	var parsedYAML struct {
		Proxies []struct {
			XHTTPOpts struct {
				MaxEachPostBytes any `yaml:"sc-max-each-post-bytes"`
				ReuseSettings    struct {
					KeepAlivePeriod any `yaml:"h-keep-alive-period"`
					MaxConnections  any `yaml:"max-connections"`
				} `yaml:"reuse-settings"`
			} `yaml:"xhttp-opts"`
		} `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(rawYAML, &parsedYAML); err != nil {
		t.Fatal(err)
	}
	xo := parsedYAML.Proxies[0].XHTTPOpts
	if xo.MaxEachPostBytes != 1000000 || xo.ReuseSettings.KeepAlivePeriod != 0 || xo.ReuseSettings.MaxConnections != 10000000 {
		t.Fatalf("unexpected integer values in YAML: %+v", xo)
	}
	if _, err := config.Parse(rawYAML); err != nil {
		t.Fatalf("the core refused the compiled YAML: %v\n%s", err, text)
	}
}
