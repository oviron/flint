package ingest

import (
	"encoding/base64"
	"strings"
	"testing"
)

const fullXrayArray = `[
  {
    "remarks": "Main",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "vless",
        "settings": {
          "vnext": [{
            "address": "198.51.100.1",
            "port": 443,
            "users": [{"id": "11111111-2222-3333-4444-555555555555", "flow": "xtls-rprx-vision", "encryption": "none", "level": 0}]
          }]
        },
        "streamSettings": {
          "network": "raw",
          "security": "reality",
          "realitySettings": {
            "serverName": "cdn.example.com",
            "publicKey": "3Vc1vBHa3AP1gEhQb0zJdzLPpGhy2RK4n5eCoR9dSUk",
            "shortId": "ab12",
            "fingerprint": "chrome"
          }
        }
      },
      {"tag": "direct", "protocol": "freedom"},
      {"tag": "block", "protocol": "blackhole"},
      {"tag": "dns-out", "protocol": "dns"}
    ]
  },
  {
    "remarks": "LTE",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "vless",
        "settings": {
          "vnext": [{
            "address": "198.51.100.2",
            "port": 8443,
            "users": [{"id": "11111111-2222-3333-4444-555555555556", "encryption": "mlkem768x25519plus.native.0rtt.example"}]
          }]
        },
        "streamSettings": {
          "network": "xhttp",
          "security": "reality",
          "realitySettings": {
            "serverName": "edge.example.com",
            "publicKey": "3Vc1vBHa3AP1gEhQb0zJdzLPpGhy2RK4n5eCoR9dSUk",
            "shortId": 12,
            "fingerprint": "firefox"
          },
          "xhttpSettings": {
            "path": "/x",
            "mode": "stream-up",
            "host": "cdn.example.com",
            "extra": {
              "xmux": {
                "cMaxReuseTimes": "5-10",
                "maxConcurrency": 2,
                "hKeepAlivePeriod": 30000
              }
            }
          }
        }
      }
    ]
  },
  {
    "remarks": "gRPC Node",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "vless",
        "settings": {
          "vnext": [{
            "address": "203.0.113.10",
            "port": 443,
            "users": [{"id": "11111111-2222-3333-4444-555555555557", "flow": ""}]
          }]
        },
        "streamSettings": {
          "network": "grpc",
          "security": "reality",
          "grpcSettings": {"serviceName": "grpc", "authority": "", "mode": false},
          "realitySettings": {
            "serverName": "sni.example.com",
            "publicKey": "3Vc1vBHa3AP1gEhQb0zJdzLPpGhy2RK4n5eCoR9dSUk",
            "shortId": "5c76",
            "fingerprint": "chrome"
          }
        }
      }
    ]
  },
  {
    "remarks": "Backup Hy2",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "hysteria",
        "settings": {"address": "203.0.113.20", "port": 8443, "version": 2},
        "streamSettings": {
          "network": "hysteria",
          "hysteriaSettings": {"version": 2, "auth": "secret-pass"},
          "security": "tls",
          "tlsSettings": {"serverName": "hy2.example.com", "fingerprint": "chrome", "alpn": ["h3"]}
        }
      }
    ]
  }
]`

func TestParseAllFullXrayArray(t *testing.T) {
	servers, refused, entries := ParseAll(fullXrayArray)
	if len(refused) != 0 || entries != 4 || len(servers) != 4 {
		t.Fatalf("got servers=%d refused=%v entries=%d", len(servers), refused, entries)
	}
	if servers[0].Name != "Main" || servers[0].Proxy["network"] != "tcp" || servers[0].Proxy["flow"] != "xtls-rprx-vision" {
		t.Fatalf("unexpected first server: %#v", servers[0])
	}
	lte := servers[1]
	if lte.Name != "LTE" || lte.Proxy["network"] != "xhttp" || lte.Proxy["encryption"] != "mlkem768x25519plus.native.0rtt.example" {
		t.Fatalf("unexpected LTE server: %#v", lte)
	}
	if ro := lte.Proxy["reality-opts"].(map[string]any); ro["short-id"] != "12" {
		t.Fatalf("short-id = %#v, want \"12\"", ro["short-id"])
	}
	if servers[2].Name != "gRPC Node" || servers[2].Proxy["network"] != "grpc" {
		t.Fatalf("unexpected gRPC server: %#v", servers[2])
	}
	hy2 := servers[3]
	if hy2.Name != "Backup Hy2" || hy2.Proxy["type"] != "hysteria2" || hy2.Proxy["password"] != "secret-pass" || hy2.Proxy["sni"] != "hy2.example.com" {
		t.Fatalf("unexpected hy2 server: %#v", hy2)
	}
}

func TestParseAllSingleFullXrayObjectAndBase64(t *testing.T) {
	single := `{"remarks":"Single","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"198.51.100.3","port":443,"users":[{"id":"11111111-2222-3333-4444-555555555558"}]}]},"streamSettings":{"network":"ws","security":"tls","wsSettings":{"path":"/ws","host":"ws.example.com"},"tlsSettings":{"serverName":"ws.example.com","alpn":["http/1.1"]}}},{"tag":"direct","protocol":"freedom"}]}`
	servers, refused, entries := ParseAll(single)
	if len(refused) != 0 || entries != 1 || len(servers) != 1 {
		t.Fatalf("single-line object: servers=%d refused=%v entries=%d", len(servers), refused, entries)
	}
	if servers[0].Name != "Single" || servers[0].Proxy["network"] != "ws" {
		t.Fatalf("unexpected single server: %#v", servers[0])
	}

	b64 := base64.StdEncoding.EncodeToString([]byte(single))
	serversB64, refusedB64, entriesB64 := ParseAll(b64)
	if len(refusedB64) != 0 || entriesB64 != 1 || len(serversB64) != 1 {
		t.Fatalf("base64 object: servers=%d refused=%v entries=%d", len(serversB64), refusedB64, entriesB64)
	}
}

func TestParseAllFullXrayDeduplicatesAndRefusesUnknownFields(t *testing.T) {
	dup := `[
	  {"remarks":"One","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"198.51.100.4","port":443,"users":[{"id":"11111111-2222-3333-4444-555555555559"}]}]},"streamSettings":{"network":"tcp","security":"none"}}]},
	  {"remarks":"Two","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"198.51.100.4","port":443,"users":[{"id":"11111111-2222-3333-4444-555555555559"}]}]},"streamSettings":{"network":"tcp","security":"none"}}]}
	]`
	servers, refused, entries := ParseAll(dup)
	if len(refused) != 0 || entries != 2 || len(servers) != 1 {
		t.Fatalf("dedup: servers=%d refused=%v entries=%d", len(servers), refused, entries)
	}

	unknown := `[{"remarks":"Bad","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"198.51.100.5","port":443,"users":[{"id":"11111111-2222-3333-4444-555555555559"}]}]},"streamSettings":{"network":"tcp","security":"none","sockopt":{"mark":1}}}]}]`
	servers, refused, entries = ParseAll(unknown)
	if len(servers) != 0 || entries != 1 || len(refused) != 1 || !strings.Contains(refused[0].Reason, "sockopt") {
		t.Fatalf("expected refusal naming sockopt, got servers=%d refused=%v entries=%d", len(servers), refused, entries)
	}
}
