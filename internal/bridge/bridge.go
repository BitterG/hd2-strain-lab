package bridge

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"hd2-strain-lab/internal/config"
)

const stillActive = 259

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}

// SteamLaunchOption returns the exact launch option string to paste into Steam.
func SteamLaunchOption(exePath string) string {
	return fmt.Sprintf(`"%s" --steam-bridge %%command%%`, exePath)
}

func isPlayFabBypassToken(tok string) bool {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case "playfabapi.com", ".playfabapi.com", "playfab.com", ".playfab.com":
		return true
	default:
		return false
	}
}

// BuildChildEnv constructs the environment block for the launched game process
// when the local proxy is active on proxyPort with the given settings.
// When an upstream HTTP proxy is active, PlayFab domains are omitted from NO_PROXY
// so libcurl routes PlayFab through the local proxy's non-MITM TCP tunnel -> upstream proxy.
func BuildChildEnv(baseEnv []string, proxyPort int, settings config.Settings) (childEnv []string, upstreamURL string, playfabViaProxy bool) {
	proxyURL := fmt.Sprintf("http://127.0.0.1:%d", proxyPort)
	upstreamURL = settings.EffectiveUpstreamProxyURL()
	playfabViaProxy = upstreamURL != ""

	bypassParts := make([]string, 0, 20)
	seenBypass := make(map[string]bool, 20)
	addBypass := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return
		}
		if playfabViaProxy && isPlayFabBypassToken(tok) {
			return
		}
		key := strings.ToLower(tok)
		if seenBypass[key] {
			return
		}
		seenBypass[key] = true
		bypassParts = append(bypassParts, tok)
	}

	for _, kv := range baseEnv {
		k, v, found := strings.Cut(kv, "=")
		if !found || !strings.EqualFold(k, "NO_PROXY") {
			continue
		}
		for _, tok := range strings.Split(v, ",") {
			addBypass(tok)
		}
	}

	for _, tok := range []string{
		"localhost", "127.0.0.1", "::1", "[::1]",
		"easyanticheat.net", ".easyanticheat.net",
		"easyanticheat.com", ".easyanticheat.com",
		"epicgames.com", ".epicgames.com",
		"epicgames.dev", ".epicgames.dev",
	} {
		addBypass(tok)
	}
	if !playfabViaProxy {
		for _, tok := range []string{
			"playfabapi.com", ".playfabapi.com",
			"playfab.com", ".playfab.com",
		} {
			addBypass(tok)
		}
	}
	bypass := strings.Join(bypassParts, ",")

	filtered := make([]string, 0, len(baseEnv)+3)
	for _, kv := range baseEnv {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY":
			continue
		default:
			filtered = append(filtered, kv)
		}
	}
	filtered = append(filtered,
		"HTTP_PROXY="+proxyURL,
		"HTTPS_PROXY="+proxyURL,
		"NO_PROXY="+bypass,
	)
	return filtered, upstreamURL, playfabViaProxy
}

func appendBridgeTrace(profileDir, line string) {
	if profileDir == "" {
		return
	}
	path := filepath.Join(profileDir, "proxy-trace.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(time.Now().Format("15:04:05.000 ") + line + "\n")
	_ = f.Close()
}

// RunSteamBridge implements `--steam-bridge <game_exe> [args...]`.
// When the proxy is active and reachable, it injects HTTP_PROXY/HTTPS_PROXY/NO_PROXY
// into the launched game process; otherwise it launches the game unmodified.
func RunSteamBridge(args []string) int {
	if len(args) < 1 {
		return 2
	}
	profileDir, err := config.ProfileDir()
	proxyActive := false
	proxyPort := 0
	if err == nil {
		if port, pid, ok := config.ReadSteamProxyINI(profileDir); ok && processAlive(pid) {
			conn, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 500*time.Millisecond)
			if dialErr == nil {
				_ = conn.Close()
				proxyActive = true
				proxyPort = port
			}
		}
	}

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if proxyActive {
		settings, loadErr := config.LoadSettings(profileDir)
		if loadErr != nil {
			settings = config.DefaultSettings()
		}
		childEnv, upstreamURL, playfabViaProxy := BuildChildEnv(os.Environ(), proxyPort, settings)
		cmd.Env = childEnv
		appendBridgeTrace(profileDir, fmt.Sprintf("BRIDGE_LAUNCH port=%d use_upstream=%v upstream=%q playfab_via_proxy=%v",
			proxyPort, settings.UseUpstreamProxy, upstreamURL, playfabViaProxy))
	}

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}
