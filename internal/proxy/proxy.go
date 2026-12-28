package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hd2-strain-lab/assets"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/certs"
	"hd2-strain-lab/internal/config"
)

var (
	statusPathRe     = regexp.MustCompile(`(?i)^/api/WarSeason/([0-9]+)/Status/?$`)
	warInfoPathRe    = regexp.MustCompile(`(?i)^(?:/api)?/WarSeason/([0-9]+)/WarInfo/?$`)
	effectsPathRe    = regexp.MustCompile(`(?i)^/api/WarSeason/GalacticWarEffects/?$`)
	gameClientPathRe    = regexp.MustCompile(`(?i)^/api/Configuration/GameClient/?$`)
	progItemsPathRe     = regexp.MustCompile(`(?i)^/api/Progression/items/?$`)
	progInventoryPathRe = regexp.MustCompile(`(?i)^/api/Progression/inventory/?$`)
)

const defaultStatusCacheTTL = 5 * time.Minute

type cachedStatusEntry struct {
	warID     int
	rawPlain  []byte
	headers   http.Header
	fetchedAt time.Time
}

// Stats holds real-time telemetry of the local proxy.
type Stats struct {
	Running            bool
	Port               int
	CRLURL             string
	Requests           int
	TunnelHits         int
	TunnelFailures     int
	StatusHits         int
	StatusCacheHits    int
	StatusUpstreamHits int
	Rewrites              int
	EffectsRewrites       int
	ProgItemsRewrites      int
	SyntheticEffectsAdded  int
	ItemsCatalogReady      bool
	EffectsCatalogReady    bool
	ArmoryItemsHits        int
	ArmoryItemsAdded       int
	ArmoryMissingTemplates int
	ArmoryInventoryHits    int
	ArmoryInventoryAdded   int
	AppliedArmoryDigest    string
	WarInfoHits            int
	WarInfoRewrites        int
	TerrainAppliedCount    int
	AppliedTerrainDigest   string
	LastTerrainSummary     string
	GameClientRewrites     int
	CatalogCount          int
	WarID              int
	LastMessage        string
	LastStatusAt       time.Time
	LastRewriteAt      time.Time
	AppliedPlanDigest  string
	Logs               []string
}

// Server is a pure-Go HTTP/HTTPS proxy that selectively MITMs only
// api.live.prod.thehelldiversgame.com:443 while tunneling all other traffic untouched.
type Server struct {
	mu       sync.RWMutex
	rwMu     sync.Mutex
	certs    *certs.Manager
	ln       net.Listener
	running  bool
	port     int
	crlURL   string
	leafCert *tls.Certificate

	plan       config.Plan
	settings   config.Settings
	rwCtx      *RewriteContext
	stats      Stats
	profileDir string

	lastPlanFileMod  time.Time
	lastPlanFileSize int64
	traceMu          sync.Mutex
	connSeq          atomic.Uint64

	onUpdate      func()
	onLiveStatus  func(raw []byte)
	onLiveEffects func(raw []byte)
	onLiveWarInfo func(raw []byte)

	lastWarInfoAttempt map[[2]int]time.Time
	statusCacheTTL     time.Duration
	statusCache        map[int]cachedStatusEntry

	armoryItemIDs       map[int][]uint32
	armoryAttachmentIDs map[uint32][]uint32

	// Optional overrides used by tests to point targetHost at a local TLS test server.
	testUpstreamAddr string
	testRootCAs      *x509.CertPool
}

func NewServer(cm *certs.Manager, plan config.Plan, settings config.Settings, onUpdate func(), onLiveStatus func(raw []byte)) *Server {
	rwCtx := &RewriteContext{
		AllowedEffects:            make(map[int]bool),
		EffectTypes:               make(map[int]int),
		AllowAllEffects:           settings.AllowAllEffects,
		DisableExtendedStratagems: settings.DisableExtendedStratagems,
		CampaignIDs:               make(map[int]int),
		DefenseStates:             make(map[int]DefenseState),
	}
	// Seed initial WarInfo region reference from bundled snapshot
	if doc, err := decodeJSONObject(assets.WarInfoJSON); err == nil {
		rwCtx.RegionReference = doc
	}
	armCat := catalog.LoadArmory()
	seedItemIDs := make(map[int][]uint32, len(armCat.ProgressionItemIDs))
	for k, v := range armCat.ProgressionItemIDs {
		seedItemIDs[k] = slices.Clone(v)
	}
	seedAttIDs := make(map[uint32][]uint32, len(armCat.AttachmentUnlockIDs))
	for k, v := range armCat.AttachmentUnlockIDs {
		seedAttIDs[k] = slices.Clone(v)
	}
	return &Server{
		certs:               cm,
		plan:                plan.Clone(),
		settings:            settings,
		rwCtx:               rwCtx,
		onUpdate:            onUpdate,
		onLiveStatus:        onLiveStatus,
		lastWarInfoAttempt:  make(map[[2]int]time.Time),
		statusCacheTTL:      defaultStatusCacheTTL,
		statusCache:         make(map[int]cachedStatusEntry),
		armoryItemIDs:       seedItemIDs,
		armoryAttachmentIDs: seedAttIDs,
		stats: Stats{
			LastMessage: "代理未启动",
		},
	}
}

// SeedWarData updates the proxy's RegionReference (WarInfo) and AllowedEffects catalog
// from live API payloads fetched by the UI.
func (s *Server) SeedWarData(warID int, warInfoPlain, effectsPlain []byte) {
	if len(warInfoPlain) > 0 {
		s.handleObservedWarInfo(warID, warInfoPlain)
	}
	if len(effectsPlain) > 0 {
		s.handleObservedEffects(effectsPlain)
	}
}

// SetOnLiveEffects registers an optional callback invoked with raw /GalacticWarEffects payloads.
func (s *Server) SetOnLiveEffects(fn func(raw []byte)) {
	s.mu.Lock()
	s.onLiveEffects = fn
	s.mu.Unlock()
}

// SetOnLiveWarInfo registers an optional callback invoked with raw (unrewritten) /WarInfo payloads.
func (s *Server) SetOnLiveWarInfo(fn func(raw []byte)) {
	s.mu.Lock()
	s.onLiveWarInfo = fn
	s.mu.Unlock()
}

// SetProfileDir configures the profile directory used for disk plan sync and privacy-safe proxy traces.
func (s *Server) SetProfileDir(dir string) {
	s.mu.Lock()
	s.profileDir = dir
	s.mu.Unlock()
}

// InvalidateStatusCache clears any cached raw upstream Status snapshots.
func (s *Server) InvalidateStatusCache() {
	s.mu.Lock()
	clear(s.statusCache)
	s.mu.Unlock()
}

func (s *Server) pruneContextLocked() {
	if s.rwCtx == nil {
		return
	}
	targets, err := config.NormalizeTargets(s.plan)
	if err != nil {
		if countEnabled(s.plan) == 0 {
			clear(s.rwCtx.CampaignIDs)
			clear(s.rwCtx.DefenseStates)
		}
		return
	}
	keepCampaign := make(map[int]bool, len(targets))
	keepDefense := make(map[int]bool, len(targets))
	for _, t := range targets {
		if t.Campaign {
			keepCampaign[t.Planet] = true
			if t.CampaignType == 4 {
				keepDefense[t.Planet] = true
			}
		}
	}
	for pid := range s.rwCtx.CampaignIDs {
		if !keepCampaign[pid] {
			delete(s.rwCtx.CampaignIDs, pid)
		}
	}
	for pid := range s.rwCtx.DefenseStates {
		if !keepDefense[pid] {
			delete(s.rwCtx.DefenseStates, pid)
		}
	}
}

func shortDigest(d string) string {
	if len(d) > 8 {
		return d[:8]
	}
	return d
}

func summarizePlan(plan config.Plan) string {
	parts := make([]string, 0, len(plan.Targets))
	for _, t := range plan.Targets {
		state := ""
		if !t.Enabled {
			state = "(off)"
		}
		parts = append(parts, fmt.Sprintf("%d%s:+%d/-%d", t.Planet, state, len(t.Effects), len(t.DisabledNativeEffects)))
	}
	armoryTag := ""
	if plan.Armory.Enabled && plan.Armory.HasAnyUnlock() {
		armoryTag = " armory=on"
	}
	terrainTag := ""
	if plan.Terrain.Enabled && plan.Terrain.HasAnyOverride() {
		terrainTag = fmt.Sprintf(" terrain=%d", len(plan.Terrain.Overrides))
	}
	return fmt.Sprintf("targets=%d [%s] globalDis=%d overrides=%d%s%s",
		len(plan.Targets), strings.Join(parts, ","), len(plan.DisabledGlobalEffects), len(plan.EffectValueOverrides), armoryTag, terrainTag)
}

func (s *Server) resetTraceLog() {
	s.mu.RLock()
	dir := s.profileDir
	port := s.port
	plan := s.plan.Clone()
	s.mu.RUnlock()
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "proxy-trace.log")
	line := fmt.Sprintf("%s === session start port=%d digest=%s %s ===\n",
		time.Now().Format("15:04:05.000"), port, shortDigest(plan.Digest()), summarizePlan(plan))
	s.traceMu.Lock()
	_ = os.WriteFile(path, []byte(line), 0o644)
	s.traceMu.Unlock()
}

func (s *Server) writeTrace(format string, args ...any) {
	s.mu.RLock()
	dir := s.profileDir
	s.mu.RUnlock()
	if dir == "" {
		return
	}
	path := filepath.Join(dir, "proxy-trace.log")
	line := time.Now().Format("15:04:05.000 ") + fmt.Sprintf(format, args...) + "\n"
	s.traceMu.Lock()
	defer s.traceMu.Unlock()
	if st, err := os.Stat(path); err == nil && st.Size() > 512*1024 {
		header := time.Now().Format("15:04:05.000 ") + "=== trace log rotated (>512KB) ===\n"
		_ = os.WriteFile(path, []byte(header), 0o644)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

func extractEffectsByPlanet(raw []byte) map[int][]int {
	out := make(map[int][]int)
	if len(raw) == 0 {
		return out
	}
	doc, err := decodeJSONObject(raw)
	if err != nil {
		return out
	}
	rows, ok := asSlice(doc["planetActiveEffects"])
	if !ok {
		return out
	}
	for _, r := range rows {
		m, ok := asMap(r)
		if !ok {
			continue
		}
		pid, okP := asInt(m["index"])
		eid, okE := asInt(m["galacticEffectId"])
		if okP && okE {
			out[pid] = append(out[pid], eid)
		}
	}
	for pid := range out {
		slices.Sort(out[pid])
	}
	return out
}

func (s *Server) writeDiagnosticsSnapshot(warID int, plan config.Plan, planDigest, appliedDigest string, statusHits, rewrites int, rawStatus, outStatus []byte, summary RewriteSummary) {
	s.mu.RLock()
	dir := s.profileDir
	s.mu.RUnlock()
	if dir == "" {
		return
	}
	serverEffs := extractEffectsByPlanet(rawStatus)
	outputEffs := extractEffectsByPlanet(outStatus)

	type targetDiag struct {
		Planet                int   `json:"planet"`
		Enabled               bool  `json:"enabled"`
		ConfiguredEffects     []int `json:"configured_effects"`
		DisabledNativeEffects []int `json:"disabled_native_effects,omitempty"`
		ServerEffects         []int `json:"server_effects"`
		OutputEffects         []int `json:"output_effects"`
	}
	targetDiags := make([]targetDiag, 0, len(plan.Targets))
	for _, t := range plan.Targets {
		sEff := serverEffs[t.Planet]
		if sEff == nil {
			sEff = []int{}
		}
		oEff := outputEffs[t.Planet]
		if oEff == nil {
			oEff = []int{}
		}
		cEff := slices.Clone(t.Effects)
		if cEff == nil {
			cEff = []int{}
		}
		targetDiags = append(targetDiags, targetDiag{
			Planet:                t.Planet,
			Enabled:               t.Enabled,
			ConfiguredEffects:     cEff,
			DisabledNativeEffects: slices.Clone(t.DisabledNativeEffects),
			ServerEffects:         sEff,
			OutputEffects:         oEff,
		})
	}
	payload := struct {
		WarID             int          `json:"war_id"`
		PlanDigest        string       `json:"plan_digest"`
		AppliedPlanDigest string       `json:"applied_plan_digest"`
		StatusHits        int          `json:"status_hits"`
		Rewrites          int          `json:"rewrites"`
		ChangedCount      int          `json:"changed_count"`
		Updated           string       `json:"updated"`
		Targets           []targetDiag `json:"targets"`
	}{
		WarID:             warID,
		PlanDigest:        planDigest,
		AppliedPlanDigest: appliedDigest,
		StatusHits:        statusHits,
		Rewrites:          rewrites,
		ChangedCount:      summary.ChangedCount,
		Updated:           time.Now().Format(time.RFC3339Nano),
		Targets:           targetDiags,
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(dir, "proxy-diagnostics.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func (s *Server) syncPlanFromDiskIfChanged() {
	s.mu.RLock()
	dir := s.profileDir
	lastMod := s.lastPlanFileMod
	lastSize := s.lastPlanFileSize
	s.mu.RUnlock()
	if dir == "" {
		return
	}
	planPath := filepath.Join(dir, "war-targets.json")
	info, err := os.Stat(planPath)
	if err != nil {
		return
	}
	if info.ModTime().Equal(lastMod) && info.Size() == lastSize {
		return
	}
	loaded, err := config.LoadPlan(dir)
	if err != nil {
		return
	}
	if _, err := config.NormalizeTargets(loaded); err != nil {
		return
	}
	if _, err := config.NormalizeGlobalEffects(loaded); err != nil {
		return
	}
	if _, err := config.NormalizeDisabledGlobalEffects(loaded); err != nil {
		return
	}
	if _, err := config.NormalizeEffectValueOverrides(loaded); err != nil {
		return
	}
	if _, err := config.NormalizeArmory(loaded); err != nil {
		return
	}
	if _, err := config.NormalizeTerrain(loaded); err != nil {
		return
	}

	s.mu.Lock()
	s.lastPlanFileMod = info.ModTime()
	s.lastPlanFileSize = info.Size()
	if loaded.Digest() == s.plan.Digest() {
		s.mu.Unlock()
		return
	}
	s.plan = loaded.Clone()
	s.pruneContextLocked()
	tag := shortDigest(s.plan.Digest())
	msg := fmt.Sprintf("从磁盘 war-targets.json 同步最新方案 [%s]", tag)
	s.stats.LastMessage = msg
	s.appendLogLocked(msg)
	summaryStr := summarizePlan(s.plan)
	s.mu.Unlock()

	s.writeTrace("PLAN_DISK_SYNC digest=%s %s", tag, summaryStr)
	s.notify()
}

func (s *Server) UpdatePlan(plan config.Plan) {
	s.mu.Lock()
	s.plan = plan.Clone()
	s.pruneContextLocked()
	tag := shortDigest(s.plan.Digest())
	summaryStr := summarizePlan(s.plan)
	if s.profileDir != "" {
		if info, err := os.Stat(filepath.Join(s.profileDir, "war-targets.json")); err == nil {
			s.lastPlanFileMod = info.ModTime()
			s.lastPlanFileSize = info.Size()
		}
	}
	var extras []string
	if len(s.plan.GlobalEffects) > 0 {
		extras = append(extras, fmt.Sprintf("%d 项全星系配发", len(s.plan.GlobalEffects)))
	}
	if len(s.plan.DisabledGlobalEffects) > 0 {
		extras = append(extras, fmt.Sprintf("%d 项全局取消效果", len(s.plan.DisabledGlobalEffects)))
	}
	if len(s.plan.EffectValueOverrides) > 0 {
		extras = append(extras, fmt.Sprintf("%d 项自定义数值覆盖", len(s.plan.EffectValueOverrides)))
	}
	if s.plan.Armory.Enabled && s.plan.Armory.HasAnyUnlock() {
		extras = append(extras, "已启用军械库装备解锁")
	}
	if s.plan.Terrain.Enabled && s.plan.Terrain.HasAnyOverride() {
		extras = append(extras, fmt.Sprintf("%d 颗地形替换（重启游戏生效）", len(s.plan.Terrain.Overrides)))
	}
	if len(extras) > 0 {
		s.stats.LastMessage = fmt.Sprintf("配置已更新（%d 颗启用星球，%s）[%s]，等待游戏下次刷新", countEnabled(s.plan), strings.Join(extras, "，"), tag)
	} else {
		s.stats.LastMessage = fmt.Sprintf("配置已更新（%d 颗启用星球）[%s]，等待游戏下次刷新战况", countEnabled(s.plan), tag)
	}
	s.appendLogLocked(s.stats.LastMessage)
	s.mu.Unlock()
	s.writeTrace("PLAN_UPDATE digest=%s %s", tag, summaryStr)
	s.notify()
}

func (s *Server) UpdateSettings(settings config.Settings) {
	s.mu.Lock()
	s.settings = settings
	s.rwCtx.AllowAllEffects = settings.AllowAllEffects
	s.rwCtx.DisableExtendedStratagems = settings.DisableExtendedStratagems
	s.mu.Unlock()
}

func (s *Server) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.stats
	cp.Logs = append([]string(nil), s.stats.Logs...)
	return cp
}

func (s *Server) Start() (int, error) {
	s.mu.Lock()
	if s.running {
		p := s.port
		s.mu.Unlock()
		return p, nil
	}
	bindPort := s.settings.BindPort
	s.mu.Unlock()

	leaf, crlURL, err := s.certs.StartSessionLeaf()
	if err != nil {
		return 0, fmt.Errorf("签发会话证书失败: %w", err)
	}

	addr := fmt.Sprintf("127.0.0.1:%d", bindPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.certs.StopSessionLeaf()
		return 0, fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port

	s.mu.Lock()
	s.ln = ln
	s.port = port
	s.crlURL = crlURL
	s.leafCert = leaf
	s.running = true
	clear(s.statusCache)
	s.stats.Running = true
	s.stats.Port = port
	s.stats.CRLURL = crlURL
	s.stats.LastMessage = fmt.Sprintf("代理运行中 127.0.0.1:%d，等待游戏连接", port)
	s.appendLogLocked(s.stats.LastMessage)
	s.mu.Unlock()
	s.resetTraceLog()
	s.notify()

	go s.acceptLoop(ln)
	return port, nil
}

func (s *Server) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	ln := s.ln
	s.ln = nil
	s.running = false
	s.stats.Running = false
	s.stats.LastMessage = "代理已停止"
	s.appendLogLocked("代理已停止")
	s.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	s.certs.StopSessionLeaf()
	s.notify()
}

func (s *Server) appendLogLocked(msg string) {
	line := time.Now().Format("15:04:05 ") + msg
	s.stats.Logs = append(s.stats.Logs, line)
	if len(s.stats.Logs) > 120 {
		s.stats.Logs = s.stats.Logs[len(s.stats.Logs)-120:]
	}
}

func (s *Server) notify() {
	if s.onUpdate != nil {
		s.onUpdate()
	}
}

func countEnabled(p config.Plan) int {
	n := 0
	for _, t := range p.Targets {
		if t.Enabled {
			n++
		}
	}
	return n
}

func (s *Server) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(clientConn net.Conn) {
	defer clientConn.Close()
	_ = clientConn.SetDeadline(time.Now().Add(30 * time.Second))

	br := bufio.NewReader(clientConn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	_ = clientConn.SetDeadline(time.Time{})

	if req.Method == http.MethodConnect {
		host, portStr, err := net.SplitHostPort(req.Host)
		if err != nil {
			host = req.Host
			portStr = "443"
		}
		isTarget := strings.EqualFold(host, certs.TargetHost) && portStr == "443"
		if isTarget {
			s.handleTargetMITM(clientConn, br)
			return
		}
		s.tunnelDirect(clientConn, br, req.Host)
		return
	}

	// Plain HTTP request (non-CONNECT): forward directly
	s.forwardPlainHTTP(clientConn, br, req)
}

func (s *Server) dialUpstream(ctx context.Context, targetAddr string) (net.Conn, error) {
	conn, _, err := s.dialUpstreamWithVia(ctx, targetAddr)
	return conn, err
}

func (s *Server) dialUpstreamWithVia(ctx context.Context, targetAddr string) (net.Conn, string, error) {
	s.mu.RLock()
	settings := s.settings
	localPort := s.port
	s.mu.RUnlock()

	targetHost, _, splitErr := net.SplitHostPort(targetAddr)
	if splitErr != nil {
		targetHost = targetAddr
	}

	if !config.IsLoopbackHost(targetHost) {
		if upstreamURL := settings.EffectiveUpstreamProxyURL(); upstreamURL != "" {
			u, err := url.Parse(upstreamURL)
			isSelfLoop := localPort > 0 && u != nil && (u.Host == fmt.Sprintf("127.0.0.1:%d", localPort) || strings.EqualFold(u.Host, fmt.Sprintf("localhost:%d", localPort)))
			if err == nil && u.Host != "" && !isSelfLoop {
				via := "upstream:" + u.Host
				d := &net.Dialer{Timeout: 10 * time.Second}
				upConn, err := d.DialContext(ctx, "tcp", u.Host)
				if err != nil {
					return nil, via, err
				}
				_ = upConn.SetDeadline(time.Now().Add(15 * time.Second))
				var authHeader string
				if u.User != nil {
					pass, _ := u.User.Password()
					cred := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + pass))
					authHeader = "Proxy-Authorization: Basic " + cred + "\r\n"
				}
				connectReq := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", targetAddr, targetAddr, authHeader)
				if _, err := upConn.Write([]byte(connectReq)); err != nil {
					_ = upConn.Close()
					return nil, via, err
				}
				ubr := bufio.NewReader(upConn)
				resp, err := http.ReadResponse(ubr, &http.Request{Method: http.MethodConnect})
				if err != nil {
					_ = upConn.Close()
					return nil, via, err
				}
				_ = resp.Body.Close()
				if resp.StatusCode != 200 {
					_ = upConn.Close()
					return nil, via, fmt.Errorf("上游代理 CONNECT 返回 %d", resp.StatusCode)
				}
				_ = upConn.SetDeadline(time.Time{})
				if ubr.Buffered() > 0 {
					return &bufferedConn{Conn: upConn, r: ubr}, via, nil
				}
				return upConn, via, nil
			}
		}
	}

	d := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", targetAddr)
	return conn, "direct", err
}

func (s *Server) tunnelDirect(clientConn net.Conn, br *bufio.Reader, targetAddr string) {
	if _, _, err := net.SplitHostPort(targetAddr); err != nil {
		targetAddr = net.JoinHostPort(targetAddr, "443")
	}
	started := time.Now()
	upConn, via, err := s.dialUpstreamWithVia(context.Background(), targetAddr)
	ms := time.Since(started).Milliseconds()
	if err != nil {
		s.mu.Lock()
		s.stats.TunnelFailures++
		s.mu.Unlock()
		s.writeTrace("TUNNEL_FAIL host=%s via=%s ms=%d err=%q", targetAddr, via, ms, err.Error())
		_, _ = clientConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
		return
	}
	defer upConn.Close()

	s.mu.Lock()
	s.stats.Requests++
	s.stats.TunnelHits++
	s.mu.Unlock()
	s.writeTrace("TUNNEL_OPEN host=%s via=%s ms=%d", targetAddr, via, ms)

	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	relayBidirectional(&bufferedConn{Conn: clientConn, r: br}, upConn)
}

func (s *Server) forwardPlainHTTP(clientConn net.Conn, br *bufio.Reader, req *http.Request) {
	host := req.Host
	if host == "" && req.URL != nil {
		host = req.URL.Host
	}
	if host == "" {
		return
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, "80")
	}
	upConn, via, err := s.dialUpstreamWithVia(context.Background(), host)
	if err != nil {
		s.mu.Lock()
		s.stats.TunnelFailures++
		s.mu.Unlock()
		s.writeTrace("PLAIN_HTTP_FAIL host=%s via=%s err=%q", host, via, err.Error())
		_, _ = clientConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
		return
	}
	defer upConn.Close()

	s.mu.Lock()
	s.stats.Requests++
	s.stats.TunnelHits++
	s.mu.Unlock()
	s.writeTrace("PLAIN_HTTP host=%s via=%s method=%s", host, via, req.Method)

	req.RequestURI = ""
	if req.URL != nil && req.URL.IsAbs() {
		req.URL.Scheme = ""
		req.URL.Host = ""
	}
	req.Header.Del("Proxy-Connection")
	req.Header.Del("Proxy-Authorization")
	req.Close = true
	req.Header.Set("Connection", "close")
	if err := req.Write(upConn); err != nil {
		return
	}
	relayBidirectional(&bufferedConn{Conn: clientConn, r: br}, upConn)
}

func (s *Server) handleTargetMITM(clientConn net.Conn, br *bufio.Reader) {
	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	s.mu.RLock()
	leaf := s.leafCert
	s.mu.RUnlock()
	if leaf == nil {
		return
	}

	connID := s.connSeq.Add(1)
	closeReason := "normal"
	defer func() {
		s.writeTrace("MITM_CLOSE conn=%d reason=%s", connID, closeReason)
	}()

	wrappedClient := &bufferedConn{Conn: clientConn, r: br}
	tlsClient := tls.Server(wrappedClient, &tls.Config{
		Certificates: []tls.Certificate{*leaf},
		MinVersion:   tls.VersionTLS12,
		NextProtos:   []string{"http/1.1"},
	})
	if err := tlsClient.Handshake(); err != nil {
		closeReason = "client_tls_handshake: " + err.Error()
		s.mu.Lock()
		s.stats.LastMessage = "客户端 TLS 握手失败（请检查是否已安装并信任本机证书）"
		s.appendLogLocked(s.stats.LastMessage + ": " + err.Error())
		s.mu.Unlock()
		s.notify()
		return
	}
	defer tlsClient.Close()
	s.writeTrace("MITM_OPEN conn=%d alpn=%q", connID, tlsClient.ConnectionState().NegotiatedProtocol)

	clientReader := bufio.NewReader(tlsClient)
	transport := &http.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			s.mu.RLock()
			overrideAddr := s.testUpstreamAddr
			rootCAs := s.testRootCAs
			s.mu.RUnlock()
			if overrideAddr != "" {
				addr = overrideAddr
			}
			raw, err := s.dialUpstream(ctx, addr)
			if err != nil {
				return nil, err
			}
			tlsUp := tls.Client(raw, &tls.Config{
				ServerName: certs.TargetHost,
				RootCAs:    rootCAs,
				MinVersion: tls.VersionTLS12,
				NextProtos: []string{"http/1.1"},
			})
			if err := tlsUp.HandshakeContext(ctx); err != nil {
				_ = raw.Close()
				return nil, err
			}
			return tlsUp, nil
		},
		DisableCompression:    true,
		IdleConnTimeout:       30 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	defer transport.CloseIdleConnections()

	for {
		req, err := http.ReadRequest(clientReader)
		if err != nil {
			closeReason = "read_req: " + err.Error()
			return
		}
		reqStart := time.Now()

		path := req.URL.Path
		isStatus := statusPathRe.MatchString(path)
		isWarInfo := warInfoPathRe.MatchString(path)
		isEffects := effectsPathRe.MatchString(path)
		isGameClient := gameClientPathRe.MatchString(path)
		isProgItems := progItemsPathRe.MatchString(path)
		isProgInventory := progInventoryPathRe.MatchString(path)

		reqAE := req.Header.Get("Accept-Encoding")
		reqCC := req.Header.Get("Cache-Control")
		reqINM := req.Header.Get("If-None-Match") != "" || req.Header.Get("If-Modified-Since") != ""
		reqConn := req.Header.Get("Connection")
		reqExp := req.Header.Get("Expect")

		s.mu.Lock()
		s.stats.Requests++
		s.mu.Unlock()

		if req.Method == http.MethodGet && isStatus {
			var warID int
			if m := statusPathRe.FindStringSubmatch(path); len(m) == 2 {
				warID, _ = strconv.Atoi(m[1])
			}
			s.mu.RLock()
			pollSec := config.NormalizeStatusPollSeconds(s.settings.StatusPollSeconds)
			ttl := s.statusCacheTTL
			if ttl <= 0 {
				ttl = defaultStatusCacheTTL
			}
			entry, hasEntry := s.statusCache[warID]
			s.mu.RUnlock()

			if pollSec < config.OfficialStatusPollSeconds && hasEntry && len(entry.rawPlain) > 0 && !entry.fetchedAt.IsZero() && time.Since(entry.fetchedAt) < ttl {
				if req.Body != nil {
					_, _ = io.Copy(io.Discard, req.Body)
					_ = req.Body.Close()
				}
				cacheAgeSec := int(time.Since(entry.fetchedAt).Seconds())
				plain := bytes.Clone(entry.rawPlain)
				s.syncPlanFromDiskIfChanged()
				s.ensureFreshRegionReference(transport, path, plain)
				patched, changed := s.handleStatusRewrite(plain)
				outBody := plain
				if changed {
					outBody = patched
				}

				s.mu.Lock()
				s.stats.StatusCacheHits++
				s.mu.Unlock()

				hdr := entry.headers.Clone()
				if hdr == nil {
					hdr = make(http.Header)
				}
				if hdr.Get("Content-Type") == "" {
					hdr.Set("Content-Type", "application/json; charset=utf-8")
				}
				hdr.Set("Date", time.Now().UTC().Format(http.TimeFormat))
				hdr.Set("st", strconv.FormatInt(time.Now().Unix(), 10))
				hdr.Set("Content-Length", strconv.Itoa(len(outBody)))
				if req.Close {
					hdr.Set("Connection", "close")
				} else {
					hdr.Set("Connection", "keep-alive")
				}
				localResp := &http.Response{
					Proto:         "HTTP/1.1",
					ProtoMajor:    1,
					ProtoMinor:    1,
					StatusCode:    http.StatusOK,
					Status:        "200 OK",
					Header:        hdr,
					ContentLength: int64(len(outBody)),
					Body:          io.NopCloser(bytes.NewReader(outBody)),
					Request:       req,
					Close:         req.Close,
				}
				if err := localResp.Write(tlsClient); err != nil {
					closeReason = "client_write: " + err.Error()
					s.writeTrace("REQ conn=%d %s %s status=200 write_err=%q ms=%d cached=true cacheAgeSec=%d rebuilt=%v outLen=%d",
						connID, req.Method, path, err.Error(), time.Since(reqStart).Milliseconds(), cacheAgeSec, changed, len(outBody))
					return
				}
				s.writeTrace("REQ conn=%d %s %s status=200 ms=%d cached=true cacheAgeSec=%d rebuilt=%v outLen=%d",
					connID, req.Method, path, time.Since(reqStart).Milliseconds(), cacheAgeSec, changed, len(outBody))
				if req.Close {
					closeReason = "http_close_header"
					return
				}
				continue
			}
		}

		// Prepare upstream request
		upReq := req.Clone(context.Background())
		upReq.URL.Scheme = "https"
		upReq.URL.Host = certs.TargetHost
		upReq.RequestURI = ""
		upReq.Host = certs.TargetHost
		if strings.EqualFold(reqExp, "100-continue") {
			_, _ = tlsClient.Write([]byte("HTTP/1.1 100 Continue\r\n\r\n"))
			upReq.Header.Del("Expect")
		}
		if req.Method == http.MethodGet && (isStatus || isWarInfo || isEffects || isGameClient || isProgItems || isProgInventory) {
			upReq.Header.Del("If-None-Match")
			upReq.Header.Del("If-Modified-Since")
			upReq.Header.Del("If-Match")
			upReq.Header.Del("If-Unmodified-Since")
			upReq.Header.Del("If-Range")
			upReq.Header.Set("Cache-Control", "no-cache")
			if strings.Contains(strings.ToLower(reqAE), "gzip") {
				upReq.Header.Set("Accept-Encoding", "gzip")
			} else {
				upReq.Header.Del("Accept-Encoding")
			}
		}

		resp, err := transport.RoundTrip(upReq)
		if err != nil {
			closeReason = "upstream_roundtrip: " + err.Error()
			s.writeTrace("REQ conn=%d %s %s err=%q ms=%d reqAE=%q reqCC=%q reqINM=%v reqConn=%q reqExp=%q",
				connID, req.Method, path, err.Error(), time.Since(reqStart).Milliseconds(), reqAE, reqCC, reqINM, reqConn, reqExp)
			s.mu.Lock()
			s.stats.LastMessage = "上游游戏 API 连接失败: " + err.Error()
			s.appendLogLocked(s.stats.LastMessage)
			s.mu.Unlock()
			s.notify()
			_, _ = tlsClient.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
			return
		}

		rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
		_ = resp.Body.Close()
		if readErr != nil {
			closeReason = "upstream_read_body: " + readErr.Error()
			s.writeTrace("REQ conn=%d %s %s status=%d read_err=%q ms=%d",
				connID, req.Method, path, resp.StatusCode, readErr.Error(), time.Since(reqStart).Milliseconds())
			_, _ = tlsClient.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"))
			return
		}

		outBody := rawBody
		rebuilt := false

		if resp.StatusCode == http.StatusOK && req.Method == http.MethodGet && (isStatus || isWarInfo || isEffects || isGameClient || isProgItems || isProgInventory) {
			if isStatus || isEffects || isProgItems || isProgInventory {
				stripResponseCacheHeaders(resp)
			}
			plain, wasGz, errGz := maybeGunzip(rawBody, resp.Header.Get("Content-Encoding"))
			if errGz != nil {
				if isStatus {
					s.mu.Lock()
					s.stats.LastMessage = "战况响应解压失败: " + errGz.Error()
					s.appendLogLocked(s.stats.LastMessage)
					s.mu.Unlock()
					s.notify()
				}
			} else {
				switch {
				case isProgItems:
					patched, changed := s.handleProgressionItemsRewrite(plain)
					if changed {
						outBody = patched
						rebuilt = true
						if wasGz {
							resp.Header.Del("Content-Encoding")
						}
						resp.TransferEncoding = nil
						resp.Header.Del("Transfer-Encoding")
						resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
						resp.ContentLength = int64(len(outBody))
					}
				case isProgInventory:
					patched, changed := s.handleProgressionInventoryRewrite(plain)
					if changed {
						outBody = patched
						rebuilt = true
						if wasGz {
							resp.Header.Del("Content-Encoding")
						}
						resp.TransferEncoding = nil
						resp.Header.Del("Transfer-Encoding")
						resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
						resp.ContentLength = int64(len(outBody))
					}
				case isEffects:
					s.handleObservedEffects(plain)
					s.mu.RLock()
					cb := s.onLiveEffects
					s.mu.RUnlock()
					if cb != nil {
						cb(plain)
					}
					patched, changed := s.handleEffectsRewrite(plain)
					if changed {
						outBody = patched
						rebuilt = true
						if wasGz {
							resp.Header.Del("Content-Encoding")
						}
						resp.TransferEncoding = nil
						resp.Header.Del("Transfer-Encoding")
						resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
						resp.ContentLength = int64(len(outBody))
					}
				case isWarInfo:
					wid := 0
					if m := warInfoPathRe.FindStringSubmatch(path); len(m) == 2 {
						wid, _ = strconv.Atoi(m[1])
					}
					// Always observe and emit the clean upstream WarInfo before applying local terrain rewrites.
					s.handleObservedWarInfo(wid, plain)
					s.mu.RLock()
					wiCB := s.onLiveWarInfo
					s.mu.RUnlock()
					if wiCB != nil {
						wiCB(plain)
					}
					stripResponseCacheHeaders(resp)
					s.syncPlanFromDiskIfChanged()
					patched, changed := s.handleWarInfoRewrite(wid, plain)
					if changed {
						outBody = patched
						rebuilt = true
						if wasGz {
							resp.Header.Del("Content-Encoding")
						}
						resp.TransferEncoding = nil
						resp.Header.Del("Transfer-Encoding")
						resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
						resp.ContentLength = int64(len(outBody))
						s.InvalidateStatusCache()
					}
				case isGameClient:
					s.mu.RLock()
					pollSec := config.NormalizeStatusPollSeconds(s.settings.StatusPollSeconds)
					s.mu.RUnlock()
					if pollSec < config.OfficialStatusPollSeconds {
						if patched, changed, prev, err := RewriteGameClientPolling(plain, pollSec); err == nil && changed {
							stripResponseCacheHeaders(resp)
							outBody = patched
							rebuilt = true
							if wasGz {
								resp.Header.Del("Content-Encoding")
							}
							resp.TransferEncoding = nil
							resp.Header.Del("Transfer-Encoding")
							resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
							resp.ContentLength = int64(len(outBody))
							s.mu.Lock()
							s.stats.GameClientRewrites++
							s.stats.LastMessage = fmt.Sprintf("已调整战况刷新频率: %ds → %ds（本地 5 分钟上游缓存）", prev, pollSec)
							s.appendLogLocked(s.stats.LastMessage)
							s.mu.Unlock()
							s.writeTrace("GAMECLIENT_REWRITE id32=%d prev=%d next=%d", GalacticWarStatusPollID32, prev, pollSec)
							go s.notify()
						}
					}
				case isStatus:
					var warID int
					if m := statusPathRe.FindStringSubmatch(path); len(m) == 2 {
						warID, _ = strconv.Atoi(m[1])
					}
					cleanHdr := resp.Header.Clone()
					cleanHdr.Del("Content-Encoding")
					cleanHdr.Del("Transfer-Encoding")
					cleanHdr.Del("Content-Length")
					cleanHdr.Del("Date")
					cleanHdr.Del("st")
					cleanHdr.Del("Connection")
					s.mu.Lock()
					s.stats.StatusUpstreamHits++
					if warID > 0 {
						s.statusCache[warID] = cachedStatusEntry{
							warID:     warID,
							rawPlain:  bytes.Clone(plain),
							headers:   cleanHdr,
							fetchedAt: time.Now(),
						}
					}
					s.mu.Unlock()

					s.syncPlanFromDiskIfChanged()
					if s.onLiveStatus != nil {
						s.onLiveStatus(plain)
					}
					s.ensureFreshRegionReference(transport, path, plain)
					patched, changed := s.handleStatusRewrite(plain)
					if changed {
						outBody = patched
						rebuilt = true
						if wasGz {
							resp.Header.Del("Content-Encoding")
						}
						resp.TransferEncoding = nil
						resp.Header.Del("Transfer-Encoding")
						resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
						resp.ContentLength = int64(len(outBody))
					}
				}
			}
		} else if req.Method == http.MethodGet && isStatus {
			s.mu.Lock()
			s.stats.LastMessage = fmt.Sprintf("收到战况 Status HTTP %d（跳过改写）", resp.StatusCode)
			s.appendLogLocked(s.stats.LastMessage)
			s.mu.Unlock()
			s.notify()
		}

		if !rebuilt && req.Method != http.MethodHead && len(resp.TransferEncoding) == 0 && resp.Header.Get("Transfer-Encoding") == "" &&
			resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified &&
			(resp.StatusCode < 100 || resp.StatusCode >= 200) {
			resp.Header.Set("Content-Length", strconv.Itoa(len(outBody)))
			resp.ContentLength = int64(len(outBody))
		}
		respCE := resp.Header.Get("Content-Encoding")
		respTE := strings.Join(resp.TransferEncoding, ",")
		respCL := resp.Header.Get("Content-Length")
		respCC := resp.Header.Get("Cache-Control")
		respETag := resp.Header.Get("ETag")
		respSt := resp.Header.Get("st")
		respConn := resp.Header.Get("Connection")

		resp.Body = io.NopCloser(bytes.NewReader(outBody))
		if err := resp.Write(tlsClient); err != nil {
			closeReason = "client_write: " + err.Error()
			s.writeTrace("REQ conn=%d %s %s status=%d write_err=%q ms=%d rebuilt=%v outLen=%d",
				connID, req.Method, path, resp.StatusCode, err.Error(), time.Since(reqStart).Milliseconds(), rebuilt, len(outBody))
			return
		}
		s.writeTrace("REQ conn=%d %s %s status=%d ms=%d reqAE=%q reqCC=%q reqINM=%v reqConn=%q reqExp=%q respCE=%q respTE=%q respCL=%q respCC=%q respETag=%q respSt=%q respConn=%q rebuilt=%v outLen=%d",
			connID, req.Method, path, resp.StatusCode, time.Since(reqStart).Milliseconds(),
			reqAE, reqCC, reqINM, reqConn, reqExp, respCE, respTE, respCL, respCC, respETag, respSt, respConn, rebuilt, len(outBody))
		if req.Close || resp.Close {
			closeReason = "http_close_header"
			return
		}
	}
}

func (s *Server) handleObservedEffects(plain []byte) {
	doc, err := decodeJSONAny(plain)
	if err != nil {
		return
	}
	var rows []any
	if m, ok := asMap(doc); ok {
		rows, _ = asSlice(m["galacticEffects"])
	} else {
		rows, _ = asSlice(doc)
	}
	if len(rows) == 0 {
		return
	}
	allowed := make(map[int]bool, len(rows))
	types := make(map[int]int, len(rows))
	for _, r := range rows {
		if rm, ok := asMap(r); ok {
			if id, okID := asInt(rm["id"]); okID && id > 0 {
				allowed[id] = true
				if et, okET := asInt(rm["effectType"]); okET {
					types[id] = et
				}
			}
		}
	}
	s.mu.Lock()
	s.rwCtx.AllowedEffects = allowed
	s.rwCtx.EffectTypes = types
	s.stats.CatalogCount = len(allowed)
	s.stats.LastMessage = fmt.Sprintf("已获取官方效果目录 (%d 条)", len(allowed))
	s.appendLogLocked(s.stats.LastMessage)
	s.mu.Unlock()
	s.notify()
}

func stripResponseCacheHeaders(resp *http.Response) {
	resp.Header.Del("ETag")
	resp.Header.Del("Last-Modified")
	resp.Header.Del("Expires")
	resp.Header.Del("Pragma")
	resp.Header.Del("Age")
	resp.Header.Del("Cache-Control")
	resp.Header.Del("Content-MD5")
	resp.Header.Del("Digest")
}

func (s *Server) handleProgressionItemsRewrite(plain []byte) ([]byte, bool) {
	s.syncPlanFromDiskIfChanged()

	// Always observe live progression category IDs from the original upstream payload
	// before any synthetic or armory rows are appended.
	if liveItems, liveAtts, obsErr := ExtractProgressionIDs(plain); obsErr == nil && (len(liveItems) > 0 || len(liveAtts) > 0) {
		s.mu.Lock()
		s.armoryItemIDs = liveItems
		s.armoryAttachmentIDs = liveAtts
		s.mu.Unlock()
	}

	s.mu.RLock()
	plan := s.plan.Clone()
	disableExt := s.settings.DisableExtendedStratagems
	s.mu.RUnlock()

	cur := plain
	armoryAdded := 0
	armoryMissing := 0
	if plan.Armory.Enabled && plan.Armory.HasAnyUnlock() {
		patchedArmory, aAdded, aMissing, aErr := RewriteArmoryCatalog(cur, plan.Armory, catalog.LoadArmory())
		s.mu.Lock()
		s.stats.ArmoryItemsHits++
		s.stats.ArmoryItemsAdded = aAdded
		s.stats.ArmoryMissingTemplates = aMissing
		if aErr != nil {
			s.stats.LastMessage = "军械库物品目录补齐跳过: " + aErr.Error()
			s.appendLogLocked(s.stats.LastMessage)
		}
		s.mu.Unlock()
		if aErr == nil {
			armoryAdded = aAdded
			armoryMissing = aMissing
			if aAdded > 0 {
				cur = patchedArmory
			}
		}
	}

	extAdded := 0
	if !disableExt {
		patchedExt, added, err := RewriteProgressionItems(cur, catalog.SyntheticStratagems())
		if err != nil {
			s.mu.Lock()
			s.stats.LastMessage = "扩展战备物品目录注入跳过: " + err.Error()
			s.appendLogLocked(s.stats.LastMessage)
			s.mu.Unlock()
		} else {
			s.mu.Lock()
			s.stats.ItemsCatalogReady = true
			s.mu.Unlock()
			if added > 0 {
				extAdded = added
				cur = patchedExt
			}
		}
	}

	if armoryAdded > 0 || extAdded > 0 {
		s.mu.Lock()
		s.stats.ProgItemsRewrites++
		switch {
		case armoryAdded > 0 && extAdded > 0:
			s.stats.LastMessage = fmt.Sprintf("已改写物品目录（军械库 +%d 项，扩展战备 +%d 项）", armoryAdded, extAdded)
		case armoryAdded > 0:
			if armoryMissing > 0 {
				s.stats.LastMessage = fmt.Sprintf("军械库物品目录已补齐 +%d 项（另有 %d 项缺少模板）", armoryAdded, armoryMissing)
			} else {
				s.stats.LastMessage = fmt.Sprintf("军械库物品目录已补齐 +%d 项", armoryAdded)
			}
		default:
			s.stats.LastMessage = fmt.Sprintf("已注册扩展战备物品目录 (+%d 项，支持全战备 15 秒热配发)", extAdded)
		}
		s.appendLogLocked(s.stats.LastMessage)
		s.mu.Unlock()
		s.writeTrace("PROG_ITEMS_REWRITE armoryAdded=%d armoryMissing=%d extAdded=%d", armoryAdded, armoryMissing, extAdded)
		go s.notify()
		return cur, true
	}

	go s.notify()
	return plain, false
}

func (s *Server) handleProgressionInventoryRewrite(plain []byte) ([]byte, bool) {
	s.syncPlanFromDiskIfChanged()

	s.mu.RLock()
	plan := s.plan.Clone()
	itemIDs := s.armoryItemIDs
	attIDs := s.armoryAttachmentIDs
	s.mu.RUnlock()

	if !plan.Armory.Enabled || !plan.Armory.HasAnyUnlock() {
		return plain, false
	}

	patched, added, err := RewriteArmoryInventory(plain, plan.Armory, catalog.LoadArmory(), itemIDs, attIDs)
	if err != nil {
		s.mu.Lock()
		s.stats.LastMessage = "军械库库存改写跳过: " + err.Error()
		s.appendLogLocked(s.stats.LastMessage)
		s.mu.Unlock()
		go s.notify()
		return plain, false
	}

	digest := plan.Armory.Digest()
	s.mu.Lock()
	s.stats.ArmoryInventoryHits++
	s.stats.ArmoryInventoryAdded = added
	s.stats.AppliedArmoryDigest = digest
	if added > 0 {
		s.stats.LastMessage = fmt.Sprintf("已应用军械库装备解锁 (+%d 项注入本地库存)", added)
	} else {
		s.stats.LastMessage = "已读取本地库存（所选解锁装备均已拥有）"
	}
	s.appendLogLocked(s.stats.LastMessage)
	s.mu.Unlock()
	s.writeTrace("PROG_INVENTORY_REWRITE added=%d digest=%s", added, shortDigest(digest))
	go s.notify()
	return patched, added > 0
}

func (s *Server) handleEffectsRewrite(plain []byte) ([]byte, bool) {
	s.mu.RLock()
	plan := s.plan.Clone()
	disableExt := s.settings.DisableExtendedStratagems
	s.mu.RUnlock()

	cur := plain
	valChanged := 0
	if len(plan.EffectValueOverrides) > 0 {
		var err error
		cur, valChanged, err = RewriteEffects(cur, plan)
		if err != nil {
			s.mu.Lock()
			s.stats.LastMessage = "效果数值改写跳过: " + err.Error()
			s.appendLogLocked(s.stats.LastMessage)
			s.mu.Unlock()
			go s.notify()
			return plain, false
		}
	}

	synAdded := 0
	if !disableExt {
		patchedSyn, added, err := InjectSyntheticStratagemEffects(cur, catalog.SyntheticStratagems())
		if err != nil {
			s.mu.Lock()
			s.stats.LastMessage = "扩展临时战备目录注入跳过: " + err.Error()
			s.appendLogLocked(s.stats.LastMessage)
			s.mu.Unlock()
			go s.notify()
			if valChanged > 0 {
				return cur, true
			}
			return plain, false
		}
		if added > 0 {
			cur = patchedSyn
			synAdded = added
		}
	}

	s.mu.Lock()
	if !disableExt {
		s.stats.EffectsCatalogReady = true
		s.stats.SyntheticEffectsAdded = synAdded
	}
	if valChanged > 0 || synAdded > 0 {
		s.stats.EffectsRewrites++
		switch {
		case valChanged > 0 && synAdded > 0:
			s.stats.LastMessage = fmt.Sprintf("已改写 GalacticWarEffects（%d 项数值覆盖 + %d 项全战备扩展目录）", valChanged, synAdded)
		case valChanged > 0:
			s.stats.LastMessage = fmt.Sprintf("已改写 GalacticWarEffects 数值（%d 项覆盖，需启动/重启游戏生效）", valChanged)
		default:
			s.stats.LastMessage = fmt.Sprintf("已注册全战备扩展临时目录 (+%d 项，局间可 15 秒热切换)", synAdded)
		}
		s.appendLogLocked(s.stats.LastMessage)
		s.mu.Unlock()
		s.writeTrace("EFFECTS_REWRITE valChanged=%d synAdded=%d", valChanged, synAdded)
		go s.notify()
		return cur, true
	}
	s.mu.Unlock()
	return plain, false
}

func (s *Server) handleObservedWarInfo(warID int, plain []byte) {
	doc, err := decodeJSONObject(plain)
	if err != nil {
		return
	}
	if _, ok := asSlice(doc["planetRegions"]); !ok {
		return
	}
	s.mu.Lock()
	s.rwCtx.RegionReference = doc
	if warID > 0 {
		s.stats.WarID = warID
	}
	s.appendLogLocked(fmt.Sprintf("已采集 WarInfo (warId=%d)", warID))
	s.mu.Unlock()
	s.notify()
}

func (s *Server) handleWarInfoRewrite(warID int, plain []byte) ([]byte, bool) {
	s.mu.Lock()
	plan := s.plan.Clone()
	s.stats.WarInfoHits++
	s.mu.Unlock()

	terrainDigest := plan.Terrain.Digest()
	patched, report, err := RewriteWarInfo(plain, plan, catalog.LoadTerrain())

	s.mu.Lock()
	if err != nil {
		s.stats.LastMessage = "WarInfo 地形改写跳过: " + err.Error()
		s.stats.LastTerrainSummary = err.Error()
		s.appendLogLocked(s.stats.LastMessage)
		s.mu.Unlock()
		s.writeTrace("WARINFO_REWRITE_ERR war=%d err=%q", warID, err.Error())
		go s.notify()
		return plain, false
	}

	if len(report.Applied) > 0 {
		s.stats.WarInfoRewrites++
		s.stats.TerrainAppliedCount = len(report.Applied)
		s.stats.AppliedTerrainDigest = terrainDigest
		var notes []string
		if report.BiomeSynced > 0 {
			notes = append(notes, fmt.Sprintf("同步 biomeId %d", report.BiomeSynced))
		}
		if report.CrossLayoutCount > 0 {
			notes = append(notes, fmt.Sprintf("跨布局 %d", report.CrossLayoutCount))
		}
		if report.RegionRiskCount > 0 {
			notes = append(notes, fmt.Sprintf("含城市 %d", report.RegionRiskCount))
		}
		if len(report.SkippedStale) > 0 {
			notes = append(notes, fmt.Sprintf("过期跳过 %d", len(report.SkippedStale)))
		}
		if len(report.SkippedInvalid) > 0 {
			notes = append(notes, fmt.Sprintf("无效/模板跳过 %d", len(report.SkippedInvalid)))
		}
		summary := fmt.Sprintf("已替换 %d 颗星球地形", len(report.Applied))
		if len(notes) > 0 {
			summary += "（" + strings.Join(notes, "，") + "）"
		}
		s.stats.LastTerrainSummary = summary
		s.stats.LastMessage = fmt.Sprintf("WarInfo 改写 #%d：%s", s.stats.WarInfoRewrites, summary)
		s.appendLogLocked(s.stats.LastMessage)
		s.mu.Unlock()
		s.writeTrace("WARINFO_REWRITE war=%d layout=%d applied=%d biomeSynced=%d crossLayout=%d regionRisk=%d skippedStale=%v skippedInvalid=%v",
			warID, report.LayoutVersion, len(report.Applied), report.BiomeSynced, report.CrossLayoutCount, report.RegionRiskCount, report.SkippedStale, report.SkippedInvalid)
		go s.notify()
		return patched, true
	}

	if plan.Terrain.Enabled && plan.Terrain.HasAnyOverride() {
		var skipNotes []string
		if len(report.SkippedStale) > 0 {
			skipNotes = append(skipNotes, fmt.Sprintf("原版地形已变化跳过 %d 颗", len(report.SkippedStale)))
		}
		if len(report.SkippedInvalid) > 0 {
			skipNotes = append(skipNotes, fmt.Sprintf("无效或模板拦截 %d 颗", len(report.SkippedInvalid)))
		}
		if len(skipNotes) > 0 {
			s.stats.LastTerrainSummary = strings.Join(skipNotes, "，")
			s.stats.LastMessage = "WarInfo 未应用地形替换：" + s.stats.LastTerrainSummary
			s.appendLogLocked(s.stats.LastMessage)
		} else {
			s.stats.AppliedTerrainDigest = terrainDigest
			s.stats.LastTerrainSummary = "已收到 WarInfo（无需变更）"
		}
	} else {
		s.stats.AppliedTerrainDigest = ""
		s.stats.TerrainAppliedCount = 0
		s.stats.LastTerrainSummary = "已收到 WarInfo（未启用地形替换）"
	}
	s.mu.Unlock()
	s.writeTrace("WARINFO_PASSTHROUGH war=%d enabled=%v overrides=%d stale=%v invalid=%v",
		warID, plan.Terrain.Enabled, len(plan.Terrain.Overrides), report.SkippedStale, report.SkippedInvalid)
	go s.notify()
	return plain, false
}

// ensureFreshRegionReference fetches /api/WarSeason/{warId}/WarInfo on-demand when
// an incoming Status has a newer layoutVersion than the cached RegionReference (matching CPV).
func (s *Server) ensureFreshRegionReference(transport *http.Transport, statusPath string, statusPlain []byte) {
	doc, err := decodeJSONObject(statusPlain)
	if err != nil {
		return
	}
	warID, okW := asInt(doc["warId"])
	if !okW || warID <= 0 {
		if m := statusPathRe.FindStringSubmatch(statusPath); len(m) == 2 {
			warID, _ = strconv.Atoi(m[1])
		}
	}
	if warID <= 0 {
		return
	}
	layout, okL := asInt(doc["layoutVersion"])
	if !okL {
		return
	}

	s.mu.Lock()
	needFetch := false
	if s.rwCtx.RegionReference == nil {
		needFetch = true
	} else {
		rw, okRW := asInt(s.rwCtx.RegionReference["warId"])
		rl, okRL := asInt(s.rwCtx.RegionReference["layoutVersion"])
		if !okRW || rw != warID || !okRL || rl != layout {
			needFetch = true
		}
	}
	if !needFetch {
		s.mu.Unlock()
		return
	}
	key := [2]int{warID, layout}
	if last, ok := s.lastWarInfoAttempt[key]; ok && time.Since(last) < 15*time.Second {
		s.mu.Unlock()
		return
	}
	s.lastWarInfoAttempt[key] = time.Now()
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://%s/api/WarSeason/%d/WarInfo", certs.TargetHost, warID), nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en-US")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return
	}
	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK {
		return
	}
	plain, _, errGz := maybeGunzip(rawBody, resp.Header.Get("Content-Encoding"))
	if errGz != nil {
		return
	}
	s.handleObservedWarInfo(warID, plain)
}

func (s *Server) handleStatusRewrite(plain []byte) ([]byte, bool) {
	s.rwMu.Lock()
	defer s.rwMu.Unlock()

	incomingWarID := 0
	if doc, err := decodeJSONObject(plain); err == nil {
		if wid, ok := asInt(doc["warId"]); ok && wid > 0 {
			incomingWarID = wid
		}
	}

	s.mu.Lock()
	plan := s.plan.Clone()
	prevWarID := s.stats.WarID
	if incomingWarID > 0 && prevWarID > 0 && incomingWarID != prevWarID {
		clear(s.rwCtx.CampaignIDs)
		clear(s.rwCtx.DefenseStates)
	}
	localCtx := &RewriteContext{
		AllowedEffects:            maps.Clone(s.rwCtx.AllowedEffects),
		EffectTypes:               maps.Clone(s.rwCtx.EffectTypes),
		AllowAllEffects:           s.rwCtx.AllowAllEffects,
		DisableExtendedStratagems: s.rwCtx.DisableExtendedStratagems,
		RegionReference:           s.rwCtx.RegionReference,
		CampaignIDs:               maps.Clone(s.rwCtx.CampaignIDs),
		DefenseStates:             maps.Clone(s.rwCtx.DefenseStates),
	}
	if localCtx.CampaignIDs == nil {
		localCtx.CampaignIDs = make(map[int]int)
	}
	if localCtx.DefenseStates == nil {
		localCtx.DefenseStates = make(map[int]DefenseState)
	}
	s.stats.StatusHits++
	s.mu.Unlock()

	planDigest := plan.Digest()
	patched, summary, err := RewriteStatus(plain, plan, localCtx)

	s.mu.Lock()
	if incomingWarID > 0 {
		s.stats.WarID = incomingWarID
	}
	if s.plan.Digest() == planDigest {
		s.rwCtx.CampaignIDs = localCtx.CampaignIDs
		s.rwCtx.DefenseStates = localCtx.DefenseStates
	}
	tag := shortDigest(planDigest)
	if err != nil {
		s.stats.LastMessage = "战况改写跳过: " + err.Error()
		s.appendLogLocked(s.stats.LastMessage)
		s.mu.Unlock()
		s.writeTrace("STATUS_REWRITE_ERR war=%d digest=%s err=%q", incomingWarID, tag, err.Error())
		go s.notify()
		return plain, false
	}

	now := time.Now()
	outForDiag := plain
	s.stats.LastStatusAt = now
	if summary.ChangedCount > 0 {
		outForDiag = patched
		s.stats.Rewrites++
		s.stats.LastRewriteAt = now
		s.stats.AppliedPlanDigest = planDigest
		if summary.PlanetsPatched == 0 {
			if summary.EffectsAdded > 0 {
				s.stats.LastMessage = fmt.Sprintf("已下发改写 #%d（全星系 +%d / -%d 效果，共 %d 处变更）[%s]",
					s.stats.Rewrites, summary.EffectsAdded, summary.EffectsRemoved, summary.ChangedCount, tag)
			} else {
				s.stats.LastMessage = fmt.Sprintf("已下发改写 #%d（全局效果 -%d，共 %d 处变更）[%s]",
					s.stats.Rewrites, summary.EffectsRemoved, summary.ChangedCount, tag)
			}
		} else {
			s.stats.LastMessage = fmt.Sprintf("已下发改写 #%d（%d 颗星球，+%d / -%d 效果，共 %d 处变更）[%s]",
				s.stats.Rewrites, summary.PlanetsPatched, summary.EffectsAdded, summary.EffectsRemoved, summary.ChangedCount, tag)
		}
		s.appendLogLocked(s.stats.LastMessage)
	} else {
		prevDigest := s.stats.AppliedPlanDigest
		s.stats.AppliedPlanDigest = planDigest
		if countEnabled(plan) == 0 && len(plan.DisabledGlobalEffects) == 0 && len(plan.GlobalEffects) == 0 {
			s.stats.LastMessage = fmt.Sprintf("收到战况 Status（已启用 0 颗星球，透传原样）[%s]", tag)
		} else {
			s.stats.LastMessage = fmt.Sprintf("收到战况 Status（配置已生效或无需新增变更）[%s]", tag)
		}
		if prevDigest != planDigest {
			s.appendLogLocked(s.stats.LastMessage)
		}
	}
	statusHits := s.stats.StatusHits
	rewrites := s.stats.Rewrites
	appliedDigest := s.stats.AppliedPlanDigest
	s.mu.Unlock()

	s.writeDiagnosticsSnapshot(incomingWarID, plan, planDigest, appliedDigest, statusHits, rewrites, plain, outForDiag, summary)
	effs := extractEffectsByPlanet(outForDiag)
	targetEffs := make([]string, 0, len(plan.Targets))
	for _, t := range plan.Targets {
		targetEffs = append(targetEffs, fmt.Sprintf("%d:%v", t.Planet, effs[t.Planet]))
	}
	s.writeTrace("STATUS_REWRITE war=%d digest=%s changed=%d (+%d/-%d) targets=[%s]",
		incomingWarID, tag, summary.ChangedCount, summary.EffectsAdded, summary.EffectsRemoved, strings.Join(targetEffs, " "))
	go s.notify()
	if summary.ChangedCount > 0 {
		return patched, true
	}
	return plain, false
}

func maybeGunzip(raw []byte, encoding string) ([]byte, bool, error) {
	if !strings.Contains(strings.ToLower(encoding), "gzip") {
		return raw, false, nil
	}
	gr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, false, err
	}
	defer gr.Close()
	out, err := io.ReadAll(io.LimitReader(gr, 32*1024*1024))
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func relayBidirectional(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

func (b *bufferedConn) CloseWrite() error {
	if cw, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// Keep unused json import referenced if needed
var _ = json.Marshal
