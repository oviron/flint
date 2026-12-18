package ingest

import (
	"encoding/json"
	"strings"

	"github.com/oviron/flint/internal/say"
)

var nonProxyXrayProtocols = map[string]bool{
	"freedom":   true,
	"blackhole": true,
	"dns":       true,
	"loopback":  true,
}

func isFullXrayConfig(raw json.RawMessage) bool {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return false
	}
	if _, hasProto := top["protocol"]; hasProto {
		return false
	}
	if _, hasType := top["type"]; hasType {
		return false
	}
	obs, hasOutbounds := top["outbounds"]
	if !hasOutbounds {
		return false
	}
	var list []json.RawMessage
	return json.Unmarshal(obs, &list) == nil
}

func parseXrayConfigs(items []json.RawMessage) (servers []Server, refused []Refusal, entries int) {
	seen := map[string]bool{}
	for _, raw := range items {
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			entries++
			refused = append(refused, Refusal{Entry: entries, Reason: say.Text(say.Errorf("not an Xray config: %w", err))})
			continue
		}
		remarks, _ := cfg["remarks"].(string)
		remarks = strings.TrimSpace(remarks)
		obs, ok := cfg["outbounds"].([]any)
		if !ok {
			// If a mixed array had a flat Throne profile, try FromThrone.
			if _, hasProto := cfg["protocol"]; hasProto {
				// handled below
			} else if _, hasType := cfg["type"]; !hasType {
				entries++
				refused = append(refused, Refusal{Entry: entries, Reason: say.Text(say.New("the Xray config has no outbounds"))})
				continue
			}
			entries++
			srv, err := FromThrone(string(raw))
			if err == nil {
				err = Check(srv)
			}
			if err != nil {
				refused = append(refused, Refusal{Entry: entries, Reason: say.Text(err)})
				continue
			}
			addUnique(&servers, seen, srv)
			continue
		}

		// Count proxy outbounds in this config so naming knows if there are several.
		proxyCount := 0
		for _, item := range obs {
			if ob, ok := item.(map[string]any); ok {
				proto, _ := ob["protocol"].(string)
				if !nonProxyXrayProtocols[proto] {
					proxyCount++
				}
			}
		}

		for _, item := range obs {
			ob, ok := item.(map[string]any)
			if !ok {
				entries++
				refused = append(refused, Refusal{Entry: entries, Reason: say.Text(say.New("outbound is not a JSON object"))})
				continue
			}
			proto, _ := ob["protocol"].(string)
			if nonProxyXrayProtocols[proto] {
				continue
			}
			entries++
			srv, err := convertXrayOutbound(ob, remarks, proxyCount > 1)
			if err != nil {
				refused = append(refused, Refusal{Entry: entries, Reason: say.Text(err)})
				continue
			}
			addUnique(&servers, seen, srv)
		}
	}
	return servers, refused, entries
}

func addUnique(servers *[]Server, seen map[string]bool, srv Server) bool {
	keyBytes, err := json.Marshal(srv.Proxy)
	if err == nil {
		key := string(keyBytes)
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	*servers = append(*servers, srv)
	return true
}

func convertXrayOutbound(ob map[string]any, remarks string, multiple bool) (Server, error) {
	o := newObject("", ob)
	tag := strings.TrimSpace(o.str("tag"))
	proto := o.str("protocol")
	var proxy map[string]any
	switch proto {
	case "vless":
		proxy = xrayVless(o)
	case "hysteria":
		proxy = xrayHysteria2(o)
	default:
		return Server{}, say.Errorf("xray protocol %q is not supported", proto)
	}
	if err := o.finish(); err != nil {
		return Server{}, err
	}

	name := remarks
	switch {
	case name == "" && tag != "":
		name = tag
	case name == "":
		name = "node"
	case multiple && tag != "" && tag != "proxy" && tag != name:
		name = name + " · " + tag
	}

	srv := Server{Name: name, Proxy: proxy}
	if err := Check(srv); err != nil {
		return Server{}, say.Errorf("%s: %w", name, err)
	}
	return srv, nil
}

func xrayHysteria2(o *object) map[string]any {
	s := o.obj("settings")
	address := s.str("address")
	port := s.num("port")
	var settingsVersion int
	if s.has("version") {
		settingsVersion = s.num("version")
	}

	st := o.obj("streamSettings")
	if net := st.str("network"); net != "" && net != "hysteria" {
		st.fail("network", say.Errorf("transport %q is not supported for hysteria", net))
	}
	hy := st.obj("hysteriaSettings")
	version := settingsVersion
	if hy.has("version") {
		version = hy.num("version")
	}
	if version != 2 {
		hy.fail("version", say.Errorf("hysteria version %d is not supported", version))
	}
	password := hy.str("auth")
	if password == "" {
		hy.fail("auth", say.New("hysteria2 password is missing"))
	}

	p := map[string]any{
		"type":     "hysteria2",
		"server":   address,
		"port":     port,
		"password": password,
		"udp":      true,
	}

	switch sec := st.str("security"); sec {
	case "tls", "":
		if st.has("tlsSettings") {
			t := st.obj("tlsSettings")
			if sni := t.str("serverName"); sni != "" {
				p["sni"] = sni
			}
			if alpn := t.strs("alpn"); len(alpn) > 0 {
				p["alpn"] = alpn
			}
			if t.has("allowInsecure") && t.boolean("allowInsecure") {
				p["skip-cert-verify"] = true
			}
			// QUIC has no uTLS in mihomo, so validate the field but do not emit client-fingerprint.
			if fp := t.str("fingerprint"); fp != "" {
				if _, ok := mapFingerprint(fp); !ok {
					t.fail("fingerprint", say.Errorf("fingerprint %q has no known counterpart in the core", fp))
				}
			}
		}
	default:
		st.fail("security", say.Errorf("security %q is not supported for hysteria2", sec))
	}
	return p
}
