package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"hd2-strain-lab/assets"
	"hd2-strain-lab/internal/catalog"
	"hd2-strain-lab/internal/certs"
	"hd2-strain-lab/internal/config"
)

func makeUpstreamTestCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: certs.TargetHost},
		DNSNames:     []string{certs.TargetHost},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func TestProxyE2EConfigDispatchAndHotReload(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// Upstream mock HD2 API server
	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/WarSeason/GalacticWarEffects":
			_, _ = w.Write([]byte(`[{"id":1142,"effectType":32},{"id":1202,"effectType":40},{"id":1203,"effectType":71}]`))
		case "/api/WarSeason/801/Status":
			_, _ = w.Write(assets.StatusSampleJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	upAddr := strings.TrimPrefix(upstream.URL, "https://")

	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        78,
				Enabled:       true,
				Effects:       []int{1142},
				Owner:         2,
				Campaign:      true,
				CampaignRace:  2,
				CampaignCount: 20,
			},
		},
	}

	srv := NewServer(cm, plan, config.DefaultSettings(), nil, nil)
	srv.testUpstreamAddr = upAddr
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	// Trust our local CA in test HTTP client
	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 10 * time.Second,
	}

	// 1. Observe GalacticWarEffects
	resp, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/GalacticWarEffects")
	if err != nil {
		t.Fatalf("GET GalacticWarEffects failed: %v", err)
	}
	_ = resp.Body.Close()
	if srv.Stats().CatalogCount != 3 {
		t.Fatalf("expected catalog count 3, got %d", srv.Stats().CatalogCount)
	}

	// 2. Request Status -> should inject 1142 on planet 78
	resp2, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/801/Status")
	if err != nil {
		t.Fatalf("GET Status failed: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()

	var doc2 map[string]any
	if err := json.Unmarshal(body2, &doc2); err != nil {
		t.Fatal(err)
	}
	if !hasPlanetEffect(doc2, 78, 1142) {
		t.Fatalf("expected effect 1142 on planet 78")
	}

	// 3. Hot-reload plan with paired effect 1202 (auto-pairs 1203)
	plan.Targets[0].Effects = []int{1142, 1202}
	srv.UpdatePlan(plan)

	resp3, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/801/Status")
	if err != nil {
		t.Fatalf("GET Status after hot-reload failed: %v", err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()

	var doc3 map[string]any
	if err := json.Unmarshal(body3, &doc3); err != nil {
		t.Fatal(err)
	}
	if !hasPlanetEffect(doc3, 78, 1202) || !hasPlanetEffect(doc3, 78, 1203) {
		t.Fatalf("expected hot-reloaded effects 1202 & 1203 on planet 78")
	}
}

func hasPlanetEffect(doc map[string]any, planetID, effectID int) bool {
	rows, _ := doc["planetActiveEffects"].([]any)
	for _, r := range rows {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		if int(m["index"].(float64)) == planetID && int(m["galacticEffectId"].(float64)) == effectID {
			return true
		}
	}
	return false
}

func TestProxyE2EGalacticWarEffectsRewrite(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/WarSeason/GalacticWarEffects" {
			_, _ = w.Write([]byte(`[{"id":1191,"effectType":72,"valueTypes":[13,2],"values":[769209189,0]}]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	plan := config.Plan{
		Schema:               2,
		EffectValueOverrides: map[int]int{1191: 500},
	}

	srv := NewServer(cm, plan, config.DefaultSettings(), nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	var observedRaw []byte
	srv.SetOnLiveEffects(func(raw []byte) {
		observedRaw = append([]byte(nil), raw...)
	})

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 10 * time.Second,
	}

	resp, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/GalacticWarEffects")
	if err != nil {
		t.Fatalf("GET GalacticWarEffects failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("invalid rewritten GalacticWarEffects JSON: %v", err)
	}
	wantRows := 1 + len(catalog.SyntheticStratagems())
	if len(rows) != wantRows || int(rows[0]["values"].([]any)[1].(float64)) != 500 {
		t.Fatalf("expected %d rows with rows[0].values[1]=500, got len=%d body=%s", wantRows, len(rows), string(body[:min(len(body), 300)]))
	}
	if srv.Stats().EffectsRewrites != 1 {
		t.Fatalf("expected EffectsRewrites=1, got %d", srv.Stats().EffectsRewrites)
	}
	if !strings.Contains(string(observedRaw), ",0]") {
		t.Fatalf("expected onLiveEffects callback to receive original upstream values, got %s", string(observedRaw))
	}
}

func TestProxyE2EHotReloadClearAndCacheHeaders(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"upstream-etag"`)
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		w.Header().Set("Expires", "Wed, 21 Oct 2026 07:28:00 GMT")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Age", "27")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		switch r.URL.Path {
		case "/api/WarSeason/GalacticWarEffects":
			_, _ = w.Write([]byte(`[{"id":1142,"effectType":32},{"id":1191,"effectType":72,"valueTypes":[13,2],"values":[769209189,0]}]`))
		case "/api/WarSeason/801/Status":
			_, _ = w.Write(assets.StatusSampleJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	plan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{
				Planet:        0,
				Enabled:       true,
				Effects:       []int{1142},
				Owner:         1,
				Campaign:      true,
				CampaignType:  4,
				CampaignRace:  2,
				CampaignCount: 20,
				DefenseSource: 78,
				DefenseLevel:  20,
				DefenseHours:  48,
				DefenseCount:  38,
			},
		},
	}

	srv := NewServer(cm, plan, config.DefaultSettings(), nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	// Mutating caller's plan slice after NewServer/UpdatePlan must not affect server plan.
	plan.Targets[0].Effects[0] = 999999

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 10 * time.Second,
	}

	assertCacheHeadersStripped := func(label string, h http.Header) {
		t.Helper()
		for _, k := range []string{"Cache-Control", "ETag", "Last-Modified", "Expires", "Pragma", "Age"} {
			if got := h.Get(k); got != "" {
				t.Fatalf("%s: expected %s stripped (empty), got %q", label, k, got)
			}
		}
	}

	// 1. Prime effects & status (rewritten response)
	effResp, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/GalacticWarEffects")
	if err != nil {
		t.Fatal(err)
	}
	_ = effResp.Body.Close()
	assertCacheHeadersStripped("GalacticWarEffects", effResp.Header)

	stResp, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/801/Status")
	if err != nil {
		t.Fatal(err)
	}
	stBody, _ := io.ReadAll(stResp.Body)
	_ = stResp.Body.Close()
	var stDoc map[string]any
	if err := json.Unmarshal(stBody, &stDoc); err != nil {
		t.Fatal(err)
	}
	if !hasPlanetEffect(stDoc, 0, 1142) {
		t.Fatalf("expected effect 1142 on planet 0")
	}
	assertCacheHeadersStripped("rewritten Status", stResp.Header)
	firstSt := srv.Stats()
	if got, want := firstSt.AppliedPlanDigest, srv.plan.Digest(); got != want {
		t.Fatalf("expected AppliedPlanDigest=%s after rewrite, got %s", want, got)
	}
	if firstSt.LastStatusAt.IsZero() {
		t.Fatalf("expected LastStatusAt to be set after rewritten Status")
	}

	// 2. Clear plan -> hot reload must revert to upstream & strip caching headers even on passthrough
	clearedPlan := config.Plan{Schema: 2}
	srv.UpdatePlan(clearedPlan)
	srv.mu.RLock()
	camLen, defLen := len(srv.rwCtx.CampaignIDs), len(srv.rwCtx.DefenseStates)
	srv.mu.RUnlock()
	if camLen != 0 || defLen != 0 {
		t.Fatalf("expected CampaignIDs and DefenseStates pruned on UpdatePlan, got %d / %d", camLen, defLen)
	}

	stResp2, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/801/Status")
	if err != nil {
		t.Fatal(err)
	}
	stBody2, _ := io.ReadAll(stResp2.Body)
	_ = stResp2.Body.Close()
	var stDoc2 map[string]any
	if err := json.Unmarshal(stBody2, &stDoc2); err != nil {
		t.Fatal(err)
	}
	if hasPlanetEffect(stDoc2, 0, 1142) {
		t.Fatalf("expected effect 1142 removed after hot-reload clear")
	}
	assertCacheHeadersStripped("passthrough Status after clear", stResp2.Header)
	secondSt := srv.Stats()
	if got, want := secondSt.AppliedPlanDigest, clearedPlan.Digest(); got != want {
		t.Fatalf("expected AppliedPlanDigest=%s after clear passthrough, got %s", want, got)
	}
	if secondSt.LastStatusAt.IsZero() || secondSt.LastStatusAt.Before(firstSt.LastStatusAt) {
		t.Fatalf("expected LastStatusAt to advance after second Status hit, first=%v second=%v", firstSt.LastStatusAt, secondSt.LastStatusAt)
	}
}

func TestProxyE2EChunkedGzipBrotliAvoidanceAndKeepAliveHotReload(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/WarSeason/801/Status" {
			ae := strings.ToLower(r.Header.Get("Accept-Encoding"))
			if !strings.Contains(ae, "gzip") || strings.Contains(ae, "br") {
				t.Errorf("unexpected upstream Accept-Encoding: %q (must request gzip without br)", r.Header.Get("Accept-Encoding"))
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(http.StatusOK)

			gz := gzip.NewWriter(w)
			_, _ = gz.Write(assets.StatusSampleJSON)
			_ = gz.Close()
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush() // Force chunked transfer encoding on upstream response
			}
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	planA := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 259, Enabled: true, Effects: []int{1142}},
		},
	}
	planB := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 259, Enabled: true, Effects: []int{1202}},
		},
	}
	emptyPlan := config.Plan{Schema: 2}

	settings := config.DefaultSettings()
	settings.AllowAllEffects = true
	srv := NewServer(cm, planA, settings, nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:              http.ProxyURL(proxyURL),
			TLSClientConfig:    &tls.Config{RootCAs: clientPool},
			DisableCompression: true,
		},
		Timeout: 10 * time.Second,
	}

	fetchStatus := func() (*http.Response, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "https://"+certs.TargetHost+"/api/WarSeason/801/Status", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept-Encoding", "gzip, deflate, br")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET Status failed: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("read Status body failed: %v", err)
		}
		if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
			gr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Fatalf("gzip reader failed: %v", err)
			}
			plain, err := io.ReadAll(gr)
			_ = gr.Close()
			if err != nil {
				t.Fatalf("gzip read failed: %v", err)
			}
			body = plain
		}
		var doc map[string]any
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatalf("unmarshal Status JSON failed: %v (len=%d)", err, len(body))
		}
		return resp, doc
	}

	// 1. Initial planA: planet 259 gets 1142, chunked gzip rebuilt cleanly with Content-Length & no Cache-Control.
	respA, docA := fetchStatus()
	if !hasPlanetEffect(docA, 259, 1142) {
		t.Fatalf("expected effect 1142 on planet 259 under planA")
	}
	if respA.ContentLength <= 0 || len(respA.TransferEncoding) != 0 {
		t.Fatalf("expected non-chunked Content-Length response after rewrite, got ContentLength=%d TransferEncoding=%v", respA.ContentLength, respA.TransferEncoding)
	}
	if cc := respA.Header.Get("Cache-Control"); cc != "" {
		t.Fatalf("expected empty Cache-Control, got %q", cc)
	}
	if srv.Stats().AppliedPlanDigest != planA.Digest() {
		t.Fatalf("expected AppliedPlanDigest=%s, got %s", planA.Digest(), srv.Stats().AppliedPlanDigest)
	}

	// 2. Hot-reload to planB on the same keep-alive client: 1142 removed, 1202 & paired 1203 added.
	srv.UpdatePlan(planB)
	_, docB := fetchStatus()
	if hasPlanetEffect(docB, 259, 1142) {
		t.Fatalf("expected stale effect 1142 gone after hot-reload to planB")
	}
	if !hasPlanetEffect(docB, 259, 1202) || !hasPlanetEffect(docB, 259, 1203) {
		t.Fatalf("expected hot-reloaded effects 1202 & 1203 on planet 259")
	}
	if srv.Stats().AppliedPlanDigest != planB.Digest() {
		t.Fatalf("expected AppliedPlanDigest=%s, got %s", planB.Digest(), srv.Stats().AppliedPlanDigest)
	}

	// 3. Hot-reload to emptyPlan on the same keep-alive client: reverts to upstream & updates AppliedPlanDigest.
	srv.UpdatePlan(emptyPlan)
	_, docC := fetchStatus()
	if hasPlanetEffect(docC, 259, 1202) || hasPlanetEffect(docC, 259, 1203) {
		t.Fatalf("expected effects 1202/1203 gone after hot-reload clear")
	}
	if srv.Stats().AppliedPlanDigest != emptyPlan.Digest() {
		t.Fatalf("expected AppliedPlanDigest=%s after emptyPlan passthrough, got %s", emptyPlan.Digest(), srv.Stats().AppliedPlanDigest)
	}
}

func TestProxyE2EExpectContinueNonGzipAndDiskDiagnostics(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	var sawNoAcceptEncoding bool
	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/Operation/test":
			if r.Header.Get("Expect") != "" {
				t.Errorf("expected proxy to strip Expect header, got %q", r.Header.Get("Expect"))
			}
			if r.Header.Get("Authorization") != "Bearer SECRET_TOKEN_12345" {
				t.Errorf("expected Authorization header forwarded, got %q", r.Header.Get("Authorization"))
			}
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/WarSeason/801/Status":
			ae := strings.ToLower(r.Header.Get("Accept-Encoding"))
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			if strings.Contains(ae, "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				gz := gzip.NewWriter(w)
				_, _ = gz.Write(assets.StatusSampleJSON)
				_ = gz.Close()
			} else {
				if ae == "" {
					sawNoAcceptEncoding = true
				}
				_, _ = w.Write(assets.StatusSampleJSON)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	settings := config.DefaultSettings()
	settings.AllowAllEffects = true
	srv := NewServer(cm, config.Plan{Schema: 2}, settings, nil, nil)
	srv.SetProfileDir(profileDir)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyURL(proxyURL),
			TLSClientConfig:       &tls.Config{RootCAs: clientPool},
			DisableCompression:    true,
			ExpectContinueTimeout: 2 * time.Second,
		},
		Timeout: 10 * time.Second,
	}

	// 1. POST with Expect: 100-continue and Authorization header must succeed quickly without stalling.
	postBody := bytes.Repeat([]byte(`{"payload":"x"}`), 120)
	postReq, err := http.NewRequest(http.MethodPost, "https://"+certs.TargetHost+"/api/Operation/test", bytes.NewReader(postBody))
	if err != nil {
		t.Fatal(err)
	}
	postReq.Header.Set("Expect", "100-continue")
	postReq.Header.Set("Authorization", "Bearer SECRET_TOKEN_12345")
	postReq.Header.Set("Content-Type", "application/json")

	postStart := time.Now()
	postResp, err := client.Do(postReq)
	if err != nil {
		t.Fatalf("POST with Expect: 100-continue failed: %v", err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d", postResp.StatusCode)
	}
	if elapsed := time.Since(postStart); elapsed > 1500*time.Millisecond {
		t.Fatalf("POST with Expect: 100-continue stalled (%v)", elapsed)
	}

	// 2. GET /Status WITHOUT Accept-Encoding: gzip under empty plan must stay uncompressed JSON.
	getReq1, err := http.NewRequest(http.MethodGet, "https://"+certs.TargetHost+"/api/WarSeason/801/Status", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp1, err := client.Do(getReq1)
	if err != nil {
		t.Fatalf("GET Status (non-gzip) failed: %v", err)
	}
	body1, err := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if err != nil {
		t.Fatalf("read Status body failed: %v", err)
	}
	if !sawNoAcceptEncoding {
		t.Fatalf("expected proxy not to inject Accept-Encoding when client did not request gzip")
	}
	if resp1.Header.Get("Content-Encoding") != "" {
		t.Fatalf("expected empty Content-Encoding on non-gzip passthrough, got %q", resp1.Header.Get("Content-Encoding"))
	}
	var doc1 map[string]any
	if err := json.Unmarshal(body1, &doc1); err != nil {
		t.Fatalf("expected valid uncompressed JSON on non-gzip passthrough: %v", err)
	}

	// 3. Write updated war-targets.json directly to disk (without calling UpdatePlan) -> disk sync must pick it up.
	diskPlan := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 268, Enabled: true, Effects: []int{1308}},
		},
	}
	if err := config.SavePlan(profileDir, diskPlan); err != nil {
		t.Fatalf("SavePlan failed: %v", err)
	}

	getReq2, err := http.NewRequest(http.MethodGet, "https://"+certs.TargetHost+"/api/WarSeason/801/Status", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := client.Do(getReq2)
	if err != nil {
		t.Fatalf("GET Status after disk SavePlan failed: %v", err)
	}
	body2, err := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if err != nil {
		t.Fatalf("read Status body2 failed: %v", err)
	}
	var doc2 map[string]any
	if err := json.Unmarshal(body2, &doc2); err != nil {
		t.Fatalf("unmarshal Status body2 failed: %v", err)
	}
	if !hasPlanetEffect(doc2, 268, 1307) || !hasPlanetEffect(doc2, 268, 1308) {
		t.Fatalf("expected disk-synced effects [1307, 1308] on planet 268")
	}

	// 4. Verify proxy-trace.log and proxy-diagnostics.json exist, include planet 268 / 1308, and never leak tokens.
	traceBytes, err := os.ReadFile(filepath.Join(profileDir, "proxy-trace.log"))
	if err != nil {
		t.Fatalf("expected proxy-trace.log written: %v", err)
	}
	traceText := string(traceBytes)
	if !strings.Contains(traceText, "/api/WarSeason/801/Status") || !strings.Contains(traceText, "1308") {
		t.Fatalf("expected trace log to contain Status path and effect 1308, got:\n%s", traceText)
	}
	if strings.Contains(traceText, "SECRET_TOKEN_12345") {
		t.Fatalf("trace log leaked Authorization token!")
	}

	diagBytes, err := os.ReadFile(filepath.Join(profileDir, "proxy-diagnostics.json"))
	if err != nil {
		t.Fatalf("expected proxy-diagnostics.json written: %v", err)
	}
	diagText := string(diagBytes)
	if !strings.Contains(diagText, `"planet": 268`) || !strings.Contains(diagText, "1308") {
		t.Fatalf("expected diagnostics snapshot to contain planet 268 and 1308, got:\n%s", diagText)
	}
	if strings.Contains(diagText, "SECRET_TOKEN_12345") {
		t.Fatalf("diagnostics snapshot leaked Authorization token!")
	}
}

func TestProxyE2EGameClientPollingAndLocalStatusCache(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	var upstreamStatusHits int
	var upstreamGameClientHits int
	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/Configuration/GameClient":
			upstreamGameClientHits++
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "public,max-age=30")
			_, _ = w.Write([]byte(`{"pollingConfiguration":[{"id32":1370749971,"interval":300},{"id32":2401412089,"interval":300}]}`))
		case "/api/WarSeason/801/Status":
			upstreamStatusHits++
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "public,max-age=60")
			if strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				gz := gzip.NewWriter(w)
				_, _ = gz.Write(assets.StatusSampleJSON)
				_ = gz.Close()
			} else {
				_, _ = w.Write(assets.StatusSampleJSON)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	planA := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 259, Enabled: true, Effects: []int{1142}},
		},
	}
	planB := config.Plan{
		Schema: 2,
		Targets: []config.PlanetTarget{
			{Planet: 259, Enabled: true, Effects: []int{1202}},
		},
	}
	emptyPlan := config.Plan{Schema: 2}

	settings := config.DefaultSettings()
	settings.AllowAllEffects = true
	if settings.StatusPollSeconds != 15 {
		t.Fatalf("expected DefaultSettings().StatusPollSeconds=15, got %d", settings.StatusPollSeconds)
	}
	srv := NewServer(cm, planA, settings, nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 10 * time.Second,
	}

	getJSON := func(path string) (map[string]any, http.Header) {
		t.Helper()
		resp, err := client.Get("https://" + certs.TargetHost + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("read %s body failed: %v", path, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatalf("decode %s JSON failed: %v", path, err)
		}
		return doc, resp.Header
	}

	readPollInterval := func(doc map[string]any, targetID int) int {
		t.Helper()
		rows, _ := asSlice(doc["pollingConfiguration"])
		for _, r := range rows {
			m, _ := asMap(r)
			if id, _ := asInt(m["id32"]); id == targetID {
				iv, _ := asInt(m["interval"])
				return iv
			}
		}
		return -1
	}

	// 1. GameClient rewrites id32=1370749971 to 15 while keeping 2401412089=300.
	gcDoc1, gcHdr1 := getJSON("/api/Configuration/GameClient")
	if got := readPollInterval(gcDoc1, GalacticWarStatusPollID32); got != 15 {
		t.Fatalf("expected rewritten GalacticWarStatus interval=15, got %d", got)
	}
	if got := readPollInterval(gcDoc1, 2401412089); got != 300 {
		t.Fatalf("expected sibling interval=300, got %d", got)
	}
	if gcHdr1.Get("Cache-Control") != "" {
		t.Fatalf("expected GameClient Cache-Control stripped, got %q", gcHdr1.Get("Cache-Control"))
	}
	if srv.Stats().GameClientRewrites != 1 || upstreamGameClientHits != 1 {
		t.Fatalf("expected GameClientRewrites=1 upstream=1, got %+v upstream=%d", srv.Stats(), upstreamGameClientHits)
	}

	// 2. First GET /Status fetches upstream and injects planA (1142).
	stDoc1, stHdr1 := getJSON("/api/WarSeason/801/Status")
	if !hasPlanetEffect(stDoc1, 259, 1142) {
		t.Fatalf("expected effect 1142 on planet 259 under planA")
	}
	if stHdr1.Get("Cache-Control") != "" {
		t.Fatalf("expected Status Cache-Control stripped, got %q", stHdr1.Get("Cache-Control"))
	}
	if upstreamStatusHits != 1 || srv.Stats().StatusUpstreamHits != 1 || srv.Stats().StatusCacheHits != 0 {
		t.Fatalf("unexpected hit counts after first Status: upstream=%d stats=%+v", upstreamStatusHits, srv.Stats())
	}

	// 3. Hot-reload to planB -> GET /Status must serve from local cache (upstreamStatusHits stays 1) with planB effects!
	srv.UpdatePlan(planB)
	stDoc2, _ := getJSON("/api/WarSeason/801/Status")
	if hasPlanetEffect(stDoc2, 259, 1142) || !hasPlanetEffect(stDoc2, 259, 1202) || !hasPlanetEffect(stDoc2, 259, 1203) {
		t.Fatalf("expected cached Status hot-reloaded to planB (1202+1203, no 1142)")
	}
	if upstreamStatusHits != 1 || srv.Stats().StatusCacheHits != 1 {
		t.Fatalf("expected Status served from local cache (upstream=1, cacheHits=1), got upstream=%d stats=%+v", upstreamStatusHits, srv.Stats())
	}

	// 4. Hot-reload to emptyPlan -> GET /Status still hits local cache and cleanly reverts to raw upstream!
	srv.UpdatePlan(emptyPlan)
	stDoc3, _ := getJSON("/api/WarSeason/801/Status")
	if hasPlanetEffect(stDoc3, 259, 1142) || hasPlanetEffect(stDoc3, 259, 1202) || hasPlanetEffect(stDoc3, 259, 1203) {
		t.Fatalf("expected cached Status cleanly reverted to raw upstream on emptyPlan")
	}
	if upstreamStatusHits != 1 || srv.Stats().StatusCacheHits != 2 || srv.Stats().AppliedPlanDigest != emptyPlan.Digest() {
		t.Fatalf("expected cacheHits=2 & AppliedPlanDigest synced, got upstream=%d stats=%+v", upstreamStatusHits, srv.Stats())
	}

	// 5. Simulate 5-minute TTL expiry -> next GET /Status must refetch upstream.
	srv.mu.Lock()
	entry := srv.statusCache[801]
	entry.fetchedAt = time.Now().Add(-6 * time.Minute)
	srv.statusCache[801] = entry
	srv.mu.Unlock()
	srv.UpdatePlan(planA)
	stDoc4, _ := getJSON("/api/WarSeason/801/Status")
	if !hasPlanetEffect(stDoc4, 259, 1142) {
		t.Fatalf("expected planA applied after cache TTL expiry")
	}
	if upstreamStatusHits != 2 || srv.Stats().StatusUpstreamHits != 2 {
		t.Fatalf("expected upstream refetch after TTL expiry, got upstream=%d stats=%+v", upstreamStatusHits, srv.Stats())
	}

	// 6. Switch to official 300s -> GameClient stays 300 and Status bypasses local cache.
	official := settings
	official.StatusPollSeconds = 300
	srv.UpdateSettings(official)
	gcDoc2, _ := getJSON("/api/Configuration/GameClient")
	if got := readPollInterval(gcDoc2, GalacticWarStatusPollID32); got != 300 {
		t.Fatalf("expected official 300s interval untouched, got %d", got)
	}
	_, _ = getJSON("/api/WarSeason/801/Status")
	if upstreamStatusHits != 3 {
		t.Fatalf("expected 300s official mode to bypass local Status cache (upstream=3), got %d", upstreamStatusHits)
	}
}

func TestProxyE2EFullTemporaryStratagemsThreeEndpointChain(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/Progression/items":
			_, _ = w.Write([]byte(`[
				{"itemId":1238358532,"parentId":2474408748,"mixId":700547364,"isConsumable":true,"requiredLevel":0,"progressionCategory":10,"tags":[1342306118],"requiredItems":[],"buyPrice":[],"sellPrice":[]}
			]`))
		case "/api/WarSeason/GalacticWarEffects":
			_, _ = w.Write([]byte(`[{"id":1127,"gameplayEffectId32":0,"effectType":32,"flags":0,"valueTypes":[4,1],"values":[1982351727,0]}]`))
		case "/api/WarSeason/801/Status":
			_, _ = w.Write([]byte(`{"warId":801,"time":100,"planetStatus":[{"index":1,"owner":2},{"index":78,"owner":2}],"planetActiveEffects":[],"campaigns":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	plan := config.Plan{
		Schema:        2,
		GlobalEffects: []int{9004}, // Buzzard 200kg Bombing Run across all planets
		Targets: []config.PlanetTarget{
			{Planet: 78, Enabled: true, Effects: []int{9001}}, // Buzzard Pursuit Missile on #78
		},
	}
	srv := NewServer(cm, plan, config.DefaultSettings(), nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 10 * time.Second,
	}

	// 1. Login: GET /api/Progression/items registers Buzzards & missing stratagems without duplicating Eagle Airstrike
	respItems, err := client.Get("https://" + certs.TargetHost + "/api/Progression/items")
	if err != nil {
		t.Fatalf("GET /api/Progression/items failed: %v", err)
	}
	itemsBody, _ := io.ReadAll(respItems.Body)
	_ = respItems.Body.Close()
	if !strings.Contains(string(itemsBody), `"mixId":1595311067`) || !strings.Contains(string(itemsBody), `"mixId":4092289539`) {
		t.Fatalf("expected Buzzard mixIds registered in /api/Progression/items")
	}
	var e2eItems []map[string]any
	decItems := json.NewDecoder(strings.NewReader(string(itemsBody)))
	decItems.UseNumber()
	if err := decItems.Decode(&e2eItems); err != nil {
		t.Fatalf("decode /api/Progression/items response failed: %v", err)
	}
	e2eByMix := make(map[uint32]map[string]any, len(e2eItems))
	for _, row := range e2eItems {
		if mid, ok := asUint32(row["mixId"]); ok {
			e2eByMix[mid] = row
		}
	}
	if eagle := e2eByMix[700547364]; eagle == nil {
		t.Fatalf("expected Eagle Airstrike row 700547364 preserved")
	} else {
		if pid, ok := asUint32(eagle["parentId"]); !ok || pid != 2474408748 {
			t.Fatalf("expected Eagle Airstrike parentId=2474408748 preserved, got %v", eagle["parentId"])
		}
		if tags, ok := asSlice(eagle["tags"]); !ok || len(tags) != 1 {
			t.Fatalf("expected Eagle Airstrike tags=[1342306118] preserved, got %v", eagle["tags"])
		}
	}
	for _, mid := range []uint32{1595311067, 4092289539, BuzzardRearmItemID, 3193487269, 4177070437, 1449420233} {
		row := e2eByMix[mid]
		if row == nil {
			t.Fatalf("expected synthetic stratagem mixId=%d in /api/Progression/items", mid)
		}
		if _, hasParent := row["parentId"]; hasParent {
			t.Fatalf("synthetic row mixId=%d leaked parentId=%v", mid, row["parentId"])
		}
		if tags, ok := asSlice(row["tags"]); !ok || len(tags) != 0 {
			t.Fatalf("synthetic row mixId=%d leaked tags=%v", mid, row["tags"])
		}
		if cons, ok := row["isConsumable"].(bool); !ok || cons {
			t.Fatalf("synthetic row mixId=%d expected isConsumable=false, got %v", mid, row["isConsumable"])
		}
	}

	// 2. Login: GET /api/WarSeason/GalacticWarEffects injects all 98 synthetic type32 definitions
	respGWE, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/GalacticWarEffects")
	if err != nil {
		t.Fatalf("GET /api/WarSeason/GalacticWarEffects failed: %v", err)
	}
	gweBody, _ := io.ReadAll(respGWE.Body)
	_ = respGWE.Body.Close()
	if !strings.Contains(string(gweBody), `"id":9001`) ||
		!strings.Contains(string(gweBody), `"values":[700547364,2]`) ||
		!strings.Contains(string(gweBody), `"values":[1595311067,2]`) ||
		!strings.Contains(string(gweBody), `"values":[4092289539,2]`) {
		t.Fatalf("expected synthetic #9001/#9004/#9026 with finite uses in /GalacticWarEffects")
	}

	stStats := srv.Stats()
	if !stStats.ItemsCatalogReady || !stStats.EffectsCatalogReady || stStats.ProgItemsRewrites != 1 {
		t.Fatalf("expected ItemsCatalogReady & EffectsCatalogReady true, got %+v", stStats)
	}

	// 3. Status poll delivers #9001 to #78 and #9004 globally
	respSt1, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/801/Status")
	if err != nil {
		t.Fatalf("GET /Status #1 failed: %v", err)
	}
	stBody1, _ := io.ReadAll(respSt1.Body)
	_ = respSt1.Body.Close()
	var stDoc1 map[string]any
	if err := json.Unmarshal(stBody1, &stDoc1); err != nil {
		t.Fatal(err)
	}
	if !hasPlanetEffect(stDoc1, 1, 9004) || !hasPlanetEffect(stDoc1, 78, 9004) || !hasPlanetEffect(stDoc1, 78, 9001) {
		t.Fatalf("expected #9004 global and #9001 on planet 78, got %v", stDoc1["planetActiveEffects"])
	}

	// 4. Hot-reload: swap to #9002 on next Status poll without refetching items/GalacticWarEffects
	plan2 := config.Plan{
		Schema:        2,
		GlobalEffects: []int{9002}, // Buzzard Heavy Strafing Run
	}
	srv.UpdatePlan(plan2)
	respSt2, err := client.Get("https://" + certs.TargetHost + "/api/WarSeason/801/Status")
	if err != nil {
		t.Fatalf("GET /Status #2 failed: %v", err)
	}
	stBody2, _ := io.ReadAll(respSt2.Body)
	_ = respSt2.Body.Close()
	var stDoc2 map[string]any
	if err := json.Unmarshal(stBody2, &stDoc2); err != nil {
		t.Fatal(err)
	}
	if !hasPlanetEffect(stDoc2, 1, 9002) || !hasPlanetEffect(stDoc2, 78, 9002) || hasPlanetEffect(stDoc2, 78, 9001) {
		t.Fatalf("expected hot-reloaded #9002 globally without #9001, got %v", stDoc2["planetActiveEffects"])
	}
}

func TestProxyE2EArmoryUnlockEndpointsAndCoexistence(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	var sawItemsIfNoneMatch, sawInvIfNoneMatch bool
	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"v1"`)
		switch {
		case r.URL.Path == "/api/Progression/items" && r.Method == http.MethodGet:
			if r.Header.Get("If-None-Match") != "" {
				sawItemsIfNoneMatch = true
			}
			_, _ = w.Write([]byte(`[
				{"itemId":2852344585,"mixId":2852344585,"progressionCategory":1,"tags":[10]},
				{"itemId":3866352840,"mixId":3866352840,"progressionCategory":1,"tags":[11]},
				{"itemId":9696495,"mixId":9696495,"progressionCategory":3,"tags":[]},
				{"itemId":196883860,"mixId":196883860,"progressionCategory":5,"tags":[]},
				{"itemId":1238358532,"parentId":2474408748,"mixId":700547364,"isConsumable":true,"requiredLevel":0,"progressionCategory":10,"tags":[1342306118],"requiredItems":[],"buyPrice":[],"sellPrice":[]},
				{"itemId":2474408748,"mixId":2474408748,"isConsumable":false,"requiredLevel":0,"progressionCategory":11,"tags":[],"requiredItems":[],"buyPrice":[],"sellPrice":[]}
			]`))
		case r.URL.Path == "/api/Progression/Items/Customize/v2":
			_, _ = w.Write([]byte(`[{"untouched":true}]`))
		case r.URL.Path == "/api/Progression/inventory" && r.Method == http.MethodGet:
			if r.Header.Get("If-None-Match") != "" {
				sawInvIfNoneMatch = true
			}
			_, _ = w.Write([]byte(`{"items":[{"mixId":1,"amount":5,"isDiscovered":true}],"loadouts":[{"id":7}]}`))
		case r.URL.Path == "/api/Progression/inventory" && r.Method == http.MethodPut:
			_, _ = w.Write([]byte(`{"items":[{"mixId":1,"amount":5,"isDiscovered":true}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	plan := config.Plan{
		Schema: 2,
		Armory: config.ArmoryPlan{
			Enabled:          true,
			UnlockPrimary:    true,
			UnlockStratagems: true,
			UnlockArmor:      true,
			UnlockBoosters:   true,
		},
	}
	// Coexistence with default DisableExtendedStratagems=false!
	srv := NewServer(cm, plan, config.DefaultSettings(), nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 10 * time.Second,
	}

	// 1. GET /api/Progression/items?refresh=1 strips If-None-Match and registers both Armory weapons/Buzzards & extended temp stratagems
	reqItems, _ := http.NewRequest(http.MethodGet, "https://"+certs.TargetHost+"/api/Progression/items?refresh=1", nil)
	reqItems.Header.Set("If-None-Match", `"old"`)
	respItems, err := client.Do(reqItems)
	if err != nil {
		t.Fatalf("GET /api/Progression/items failed: %v", err)
	}
	itemsBody, _ := io.ReadAll(respItems.Body)
	_ = respItems.Body.Close()
	if sawItemsIfNoneMatch {
		t.Fatalf("expected If-None-Match stripped on /api/Progression/items")
	}
	if respItems.Header.Get("ETag") != "" {
		t.Fatalf("expected ETag stripped on rewritten /api/Progression/items")
	}
	if bytes.Contains(itemsBody, []byte("e+")) || bytes.Contains(itemsBody, []byte("E+")) {
		t.Fatalf("unexpected scientific notation in E2E items response")
	}
	var itemRows []map[string]any
	decI := json.NewDecoder(bytes.NewReader(itemsBody))
	decI.UseNumber()
	if err := decI.Decode(&itemRows); err != nil {
		t.Fatalf("decode items response failed: %v", err)
	}
	mixCounts := make(map[uint32]int, len(itemRows))
	rowByMix := make(map[uint32]map[string]any, len(itemRows))
	for _, r := range itemRows {
		if mid, ok := asUint32(r["mixId"]); ok {
			mixCounts[mid]++
			rowByMix[mid] = r
		}
	}
	// Verify no duplicate Buzzard rows and Shear primary weapon cloned
	if mixCounts[0x7DE53646] != 1 {
		t.Fatalf("expected Shear primary 0x7DE53646 cloned once, got %d", mixCounts[0x7DE53646])
	}
	if mixCounts[0x90C07F12] != 1 {
		t.Fatalf("expected Buzzard Mini-Nuke 0x90C07F12 once without duplication, got %d", mixCounts[0x90C07F12])
	}
	if cons, _ := rowByMix[0x90C07F12]["isConsumable"].(bool); !cons {
		t.Fatalf("expected Armory-unlocked Buzzard Mini-Nuke isConsumable=true, got %v", rowByMix[0x90C07F12])
	}
	if mixCounts[BuzzardRearmItemID] != 1 {
		t.Fatalf("expected BuzzardRearmItemID registered once, got %d", mixCounts[BuzzardRearmItemID])
	}
	// Non-Armory extended temp stratagem (e.g. SOS Beacon 3193487269) remains cleanly isolated
	if sos := rowByMix[3193487269]; sos == nil {
		t.Fatalf("expected extended temp stratagem SOS Beacon registered")
	} else if _, hasP := sos["parentId"]; hasP {
		t.Fatalf("expected SOS Beacon parentless, got %v", sos["parentId"])
	}

	// 2. GET /api/Progression/inventory?refresh=1 injects primary weapons, live stratagem licenses + Buzzards, armor, boosters
	reqInv, _ := http.NewRequest(http.MethodGet, "https://"+certs.TargetHost+"/api/Progression/inventory?refresh=1", nil)
	reqInv.Header.Set("If-None-Match", `"old-inv"`)
	respInv, err := client.Do(reqInv)
	if err != nil {
		t.Fatalf("GET /api/Progression/inventory failed: %v", err)
	}
	invBody, _ := io.ReadAll(respInv.Body)
	_ = respInv.Body.Close()
	if sawInvIfNoneMatch {
		t.Fatalf("expected If-None-Match stripped on /api/Progression/inventory")
	}
	invDoc, err := decodeJSONObject(invBody)
	if err != nil {
		t.Fatalf("decode inventory failed: %v", err)
	}
	invItems, _ := asSlice(invDoc["items"])
	invByMix := make(map[uint32]map[string]any, len(invItems))
	for _, r := range invItems {
		rm := r.(map[string]any)
		mid, _ := asUint32(rm["mixId"])
		invByMix[mid] = rm
	}
	if amt, _ := asInt(invByMix[1]["amount"]); amt != 5 {
		t.Fatalf("expected existing owned mixId=1 amount=5 preserved, got %+v", invByMix[1])
	}
	for _, want := range []uint32{0x7DE53646, 2852344585, 2474408748, 0x90C07F12, 9696495, 196883860} {
		if _, ok := invByMix[want]; !ok {
			t.Fatalf("expected mixId=%d in E2E rewritten inventory", want)
		}
	}
	st := srv.Stats()
	if st.ArmoryInventoryHits != 1 || st.ArmoryInventoryAdded == 0 || st.AppliedArmoryDigest != plan.Armory.Digest() {
		t.Fatalf("unexpected armory telemetry stats: %+v", st)
	}

	// 3. PUT /api/Progression/inventory and GET /api/Progression/Items/Customize/v2 stay untouched
	reqPut, _ := http.NewRequest(http.MethodPut, "https://"+certs.TargetHost+"/api/Progression/inventory", strings.NewReader(`{}`))
	respPut, err := client.Do(reqPut)
	if err != nil {
		t.Fatalf("PUT inventory failed: %v", err)
	}
	putBody, _ := io.ReadAll(respPut.Body)
	_ = respPut.Body.Close()
	if string(putBody) != `{"items":[{"mixId":1,"amount":5,"isDiscovered":true}]}` {
		t.Fatalf("expected PUT inventory untouched, got %s", string(putBody))
	}

	respCust, err := client.Get("https://" + certs.TargetHost + "/api/Progression/Items/Customize/v2")
	if err != nil {
		t.Fatalf("GET Customize/v2 failed: %v", err)
	}
	custBody, _ := io.ReadAll(respCust.Body)
	_ = respCust.Body.Close()
	if string(custBody) != `[{"untouched":true}]` {
		t.Fatalf("expected Customize/v2 untouched, got %s", string(custBody))
	}
}

func makeHostTestCert(t *testing.T, dnsName string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(99),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func TestProxyE2ETunnelDirectPlayFabViaUpstreamProxyAndPlainHTTP(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// 1. Mock PlayFab TLS server with its own cert (NOT signed by our MITM CA).
	pfCert, pfPool := makeHostTestCert(t, "974a9.playfabapi.com")
	playfabSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/Client/LoginWithSteam" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":200,"status":"OK"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	playfabSrv.TLS = &tls.Config{Certificates: []tls.Certificate{pfCert}}
	playfabSrv.StartTLS()
	defer playfabSrv.Close()

	// 2. Mock plain-HTTP server (standard HTTP/1.1 keep-alive) simulating CRL/OCSP host.
	plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/test.crl" {
			w.Header().Set("Content-Type", "application/pkix-crl")
			_, _ = w.Write([]byte("CRL_OK"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer plainSrv.Close()

	// 3. Mock upstream HTTP CONNECT proxy (simulating Clash Verge 127.0.0.1:7890).
	upLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock upstream failed: %v", err)
	}
	defer upLn.Close()

	var seenMu sync.Mutex
	var seenTargets []string
	routes := map[string]string{
		"974a9.playfabapi.com:443": strings.TrimPrefix(playfabSrv.URL, "https://"),
		"crl3.digicert.com:80":     strings.TrimPrefix(plainSrv.URL, "http://"),
	}

	go func() {
		for {
			c, err := upLn.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				br := bufio.NewReader(client)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				seenMu.Lock()
				seenTargets = append(seenTargets, req.Host)
				seenMu.Unlock()

				dest, ok := routes[strings.ToLower(req.Host)]
				if !ok {
					_, _ = client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"))
					return
				}
				backend, err := net.DialTimeout("tcp", dest, 3*time.Second)
				if err != nil {
					_, _ = client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"))
					return
				}
				defer backend.Close()
				_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				relayBidirectional(&bufferedConn{Conn: client, r: br}, backend)
			}(c)
		}
	}()

	settings := config.DefaultSettings()
	settings.UseUpstreamProxy = true
	settings.UpstreamProxyURL = "http://" + upLn.Addr().String()
	srv := NewServer(cm, config.Plan{Schema: 2}, settings, nil, nil)
	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	localProxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	// Trust ONLY PlayFab's cert (NOT our MITM CA) to prove end-to-end TLS passthrough!
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(localProxyURL),
			TLSClientConfig: &tls.Config{RootCAs: pfPool},
		},
		Timeout: 5 * time.Second,
	}

	// Test A: PlayFab HTTPS login tunnels untouched through local proxy -> mock upstream proxy -> PlayFab TLS.
	respPF, err := client.Post("https://974a9.playfabapi.com/Client/LoginWithSteam", "application/json", strings.NewReader(`{"TitleId":"974A9"}`))
	if err != nil {
		t.Fatalf("PlayFab POST via proxy failed: %v", err)
	}
	pfBody, _ := io.ReadAll(respPF.Body)
	_ = respPF.Body.Close()
	if respPF.StatusCode != 200 || !strings.Contains(string(pfBody), `"status":"OK"`) {
		t.Fatalf("unexpected PlayFab response: status=%d body=%s", respPF.StatusCode, string(pfBody))
	}

	// Test B: Plain HTTP GET completes rapidly without keep-alive hang via mock upstream proxy.
	startPlain := time.Now()
	respPlain, err := client.Get("http://crl3.digicert.com/test.crl")
	if err != nil {
		t.Fatalf("plain HTTP GET via proxy failed: %v", err)
	}
	plainBody, _ := io.ReadAll(respPlain.Body)
	_ = respPlain.Body.Close()
	if time.Since(startPlain) > 2*time.Second {
		t.Fatalf("plain HTTP GET took too long (%v), possible keep-alive hang", time.Since(startPlain))
	}
	if respPlain.StatusCode != 200 || string(plainBody) != "CRL_OK" {
		t.Fatalf("unexpected plain HTTP response: status=%d body=%q", respPlain.StatusCode, string(plainBody))
	}

	// Test C: Loopback CRL URL via local proxy bypasses mock upstream proxy and dials directly.
	crlURL := srv.Stats().CRLURL
	if crlURL == "" {
		t.Fatalf("expected non-empty CRLURL")
	}
	respCRL, err := client.Get(crlURL)
	if err != nil {
		t.Fatalf("loopback CRL GET via proxy failed: %v", err)
	}
	_, _ = io.ReadAll(respCRL.Body)
	_ = respCRL.Body.Close()
	if respCRL.StatusCode != 200 {
		t.Fatalf("expected 200 from local CRL server, got %d", respCRL.StatusCode)
	}

	seenMu.Lock()
	gotTargets := append([]string(nil), seenTargets...)
	seenMu.Unlock()

	hasPF := false
	hasCRL := false
	for _, tgt := range gotTargets {
		if strings.EqualFold(tgt, "974a9.playfabapi.com:443") {
			hasPF = true
		}
		if strings.EqualFold(tgt, "crl3.digicert.com:80") {
			hasCRL = true
		}
		if strings.HasPrefix(tgt, "127.0.0.1:") || strings.HasPrefix(strings.ToLower(tgt), "localhost:") {
			t.Fatalf("expected loopback target to bypass upstream proxy, but upstream saw %q", tgt)
		}
	}
	if !hasPF || !hasCRL {
		t.Fatalf("expected mock upstream to see PlayFab and plain HTTP targets, got %v", gotTargets)
	}
	st := srv.Stats()
	if st.TunnelHits < 3 || st.TunnelFailures != 0 {
		t.Fatalf("unexpected tunnel telemetry: %+v", st)
	}
}

func TestProxyE2EWarInfoTerrainRewriteAndFallback(t *testing.T) {
	profileDir := t.TempDir()
	cm, err := certs.NewManager(profileDir)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	var sawConditionalHeader bool
	var upstreamMu sync.Mutex
	upCert, upPool := makeUpstreamTestCert(t)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/WarSeason/801/WarInfo" {
			upstreamMu.Lock()
			if r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "" {
				sawConditionalHeader = true
			}
			upstreamMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"warinfo-etag-1"`)
			w.Header().Set("Content-Encoding", "gzip")
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			_, _ = gz.Write(assets.WarInfoJSON)
			_ = gz.Close()
			_, _ = w.Write(buf.Bytes())
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{upCert}}
	upstream.StartTLS()
	defer upstream.Close()

	plan := config.Plan{
		Schema: 2,
		Terrain: config.TerrainPlan{
			Enabled: true,
			Overrides: []config.TerrainOverride{
				{Planet: 9, SourceSettingsHash: 2994862260, ExpectedSettingsHash: 1025193891, Note: "PINE TAR"},
			},
		},
	}

	var observedRawHash uint32
	srv := NewServer(cm, plan, config.DefaultSettings(), nil, nil)
	srv.testUpstreamAddr = strings.TrimPrefix(upstream.URL, "https://")
	srv.testRootCAs = upPool
	srv.SetOnLiveWarInfo(func(raw []byte) {
		if doc, err := decodeJSONObject(raw); err == nil {
			if infos, ok := asSlice(doc["planetInfos"]); ok && len(infos) > 9 {
				if m, okM := asMap(infos[9]); okM {
					observedRawHash, _ = asUint32(m["settingsHash"])
				}
			}
		}
	})

	port, err := srv.Start()
	if err != nil {
		t.Fatalf("proxy Start failed: %v", err)
	}
	defer srv.Stop()

	caBytes, err := os.ReadFile(cm.CACertPath())
	if err != nil {
		t.Fatal(err)
	}
	clientPool := x509.NewCertPool()
	clientPool.AppendCertsFromPEM(caBytes)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			TLSClientConfig: &tls.Config{RootCAs: clientPool},
		},
		Timeout: 5 * time.Second,
	}

	fetchWarInfo := func() (*http.Response, map[string]any) {
		req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("https://%s/api/WarSeason/801/WarInfo", certs.TargetHost), nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("If-None-Match", `"stale"`)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("WarInfo GET failed: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		plain, _, errGz := maybeGunzip(body, resp.Header.Get("Content-Encoding"))
		if errGz != nil {
			t.Fatalf("gunzip WarInfo failed: %v", errGz)
		}
		doc, err := decodeJSONObject(plain)
		if err != nil {
			t.Fatalf("decode WarInfo JSON failed: %v", err)
		}
		return resp, doc
	}

	// 1. Enabled rewrite transforms planet #9 settingsHash & planetBiomeId32 while preserving raw callback & stripping validators (without no-store)
	resp1, doc1 := fetchWarInfo()
	if resp1.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp1.StatusCode)
	}
	if resp1.Header.Get("ETag") != "" {
		t.Fatalf("expected ETag stripped, got %q", resp1.Header.Get("ETag"))
	}
	if strings.Contains(strings.ToLower(resp1.Header.Get("Cache-Control")), "no-store") {
		t.Fatalf("expected no forced Cache-Control: no-store, got %q", resp1.Header.Get("Cache-Control"))
	}
	upstreamMu.Lock()
	sawCond := sawConditionalHeader
	upstreamMu.Unlock()
	if sawCond {
		t.Fatalf("expected proxy to strip conditional headers on WarInfo request")
	}
	if observedRawHash != 1025193891 {
		t.Fatalf("expected onLiveWarInfo to receive unrewritten hash 1025193891, got %d", observedRawHash)
	}
	p9 := doc1["planetInfos"].([]any)[9].(map[string]any)
	if h, _ := asUint32(p9["settingsHash"]); h != 2994862260 {
		t.Fatalf("expected rewritten planet #9 settingsHash=2994862260, got %v", p9["settingsHash"])
	}
	if b, _ := asUint32(p9["planetBiomeId32"]); b != 2100206204 {
		t.Fatalf("expected rewritten planet #9 planetBiomeId32=2100206204, got %v", p9["planetBiomeId32"])
	}
	st1 := srv.Stats()
	if st1.WarInfoHits != 1 || st1.WarInfoRewrites != 1 || st1.TerrainAppliedCount != 1 || st1.AppliedTerrainDigest != plan.Terrain.Digest() {
		t.Fatalf("unexpected WarInfo stats after rewrite: %+v", st1)
	}

	// 2. Disable terrain plan -> returns clean original WarInfo
	plan.Terrain.Enabled = false
	srv.UpdatePlan(plan)
	_, doc2 := fetchWarInfo()
	p9Off := doc2["planetInfos"].([]any)[9].(map[string]any)
	if h, _ := asUint32(p9Off["settingsHash"]); h != 1025193891 {
		t.Fatalf("expected original hash 1025193891 when disabled, got %v", p9Off["settingsHash"])
	}
	st2 := srv.Stats()
	if st2.WarInfoHits != 2 || st2.WarInfoRewrites != 1 {
		t.Fatalf("unexpected WarInfo stats after disable: %+v", st2)
	}
}
