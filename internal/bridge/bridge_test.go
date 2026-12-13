package bridge

import (
	"strings"
	"testing"

	"hd2-strain-lab/internal/config"
)

func envToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

func TestBuildChildEnvDirectModeKeepsPlayFabBypassAndStripsAllProxy(t *testing.T) {
	base := []string{
		"PATH=C:\\Windows",
		"http_proxy=http://127.0.0.1:1111",
		"HTTPS_PROXY=http://127.0.0.1:2222",
		"ALL_PROXY=socks5://127.0.0.1:7890",
		"all_proxy=socks5://127.0.0.1:7891",
		"no_proxy=custom.local",
	}
	settings := config.DefaultSettings()
	settings.UseUpstreamProxy = false

	childEnv, upstreamURL, playfabViaProxy := BuildChildEnv(base, 54321, settings)
	if upstreamURL != "" || playfabViaProxy {
		t.Fatalf("expected direct mode (upstream=%q, playfabViaProxy=%v)", upstreamURL, playfabViaProxy)
	}

	m := envToMap(childEnv)
	if m["HTTP_PROXY"] != "http://127.0.0.1:54321" || m["HTTPS_PROXY"] != "http://127.0.0.1:54321" {
		t.Fatalf("unexpected proxy env: HTTP_PROXY=%q HTTPS_PROXY=%q", m["HTTP_PROXY"], m["HTTPS_PROXY"])
	}
	for _, forbidden := range []string{"http_proxy", "https_proxy", "no_proxy", "ALL_PROXY", "all_proxy"} {
		if _, exists := m[forbidden]; exists {
			t.Fatalf("expected %s stripped from child env, got %q", forbidden, m[forbidden])
		}
	}
	noProxy := m["NO_PROXY"]
	for _, want := range []string{"custom.local", "localhost", "127.0.0.1", "::1", "[::1]", "playfabapi.com", ".playfabapi.com", "playfab.com", ".playfab.com", "easyanticheat.net", "epicgames.com"} {
		if !strings.Contains(noProxy, want) {
			t.Fatalf("expected NO_PROXY to contain %q, got %q", want, noProxy)
		}
	}
}

func TestBuildChildEnvUpstreamModeRoutesPlayFabThroughProxy(t *testing.T) {
	base := []string{
		"PATH=C:\\Windows",
		"NO_PROXY=foo.local, .playfabapi.com, playfab.com",
		"ALL_PROXY=http://127.0.0.1:7890",
	}
	settings := config.DefaultSettings()
	settings.UseUpstreamProxy = true
	settings.UpstreamProxyURL = "http://127.0.0.1:7890"

	childEnv, upstreamURL, playfabViaProxy := BuildChildEnv(base, 54322, settings)
	if upstreamURL != "http://127.0.0.1:7890" || !playfabViaProxy {
		t.Fatalf("expected upstream mode, got upstream=%q playfabViaProxy=%v", upstreamURL, playfabViaProxy)
	}

	m := envToMap(childEnv)
	if _, exists := m["ALL_PROXY"]; exists {
		t.Fatalf("expected ALL_PROXY stripped")
	}
	noProxy := m["NO_PROXY"]
	if strings.Contains(strings.ToLower(noProxy), "playfab") {
		t.Fatalf("expected NO_PROXY to omit PlayFab domains in upstream mode, got %q", noProxy)
	}
	for _, want := range []string{"foo.local", "localhost", "127.0.0.1", "easyanticheat.net", "epicgames.com"} {
		if !strings.Contains(noProxy, want) {
			t.Fatalf("expected NO_PROXY to preserve %q, got %q", want, noProxy)
		}
	}
}

func TestConfigIsLoopbackHost(t *testing.T) {
	for _, host := range []string{"localhost", "LOCALHOST", "127.0.0.1", "127.0.0.2", "::1", "[::1]"} {
		if !config.IsLoopbackHost(host) {
			t.Fatalf("expected IsLoopbackHost(%q) == true", host)
		}
	}
	for _, host := range []string{"974a9.playfabapi.com", "api.live.prod.thehelldiversgame.com", "8.8.8.8", ""} {
		if config.IsLoopbackHost(host) {
			t.Fatalf("expected IsLoopbackHost(%q) == false", host)
		}
	}
}
