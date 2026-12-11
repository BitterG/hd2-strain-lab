package version

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// Current is the semantic version of the application (must match mygo.json).
	Current = "1.6.0"
	// Tag is the Git/GitHub Release tag for the current build.
	Tag = "v" + Current

	GitHubOwner      = "BitterG"
	GitHubRepo       = "hd2-strain-lab"
	LatestReleaseAPI = "https://api.github.com/repos/" + GitHubOwner + "/" + GitHubRepo + "/releases/latest"
	ReleasesPageURL  = "https://github.com/" + GitHubOwner + "/" + GitHubRepo + "/releases"

	repoURLPrefix       = "https://github.com/" + GitHubOwner + "/" + GitHubRepo + "/"
	defaultCheckTimeout = 6 * time.Second
	maxResponseBytes    = 1 << 20 // 1 MiB
)

// ReleaseInfo holds metadata returned by GitHub's /releases/latest API.
type ReleaseInfo struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
}

type parsedSemver struct {
	nums [4]int
	pre  []string
}

func parseSemver(raw string) (parsedSemver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return parsedSemver{}, false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var prePart string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		prePart = s[idx+1:]
		s = s[:idx]
		if prePart == "" {
			return parsedSemver{}, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 4 {
		return parsedSemver{}, false
	}
	var out parsedSemver
	for i, p := range parts {
		if p == "" {
			return parsedSemver{}, false
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return parsedSemver{}, false
			}
		}
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return parsedSemver{}, false
		}
		out.nums[i] = v
	}
	if prePart != "" {
		preParts := strings.Split(prePart, ".")
		for _, id := range preParts {
			if id == "" {
				return parsedSemver{}, false
			}
		}
		out.pre = preParts
	}
	return out, true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func comparePrerelease(a, b []string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		ai, bi := a[i], b[i]
		if ai == bi {
			continue
		}
		aNum, bNum := isAllDigits(ai), isAllDigits(bi)
		switch {
		case aNum && bNum:
			av, _ := strconv.Atoi(ai)
			bv, _ := strconv.Atoi(bi)
			if av < bv {
				return -1
			}
			if av > bv {
				return 1
			}
		case aNum && !bNum:
			return -1
		case !aNum && bNum:
			return 1
		default:
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// CompareSemver compares two semantic version strings (with optional leading "v",
// 2-4 numeric segments, optional "-prerelease", and optional "+build").
// Returns -1 if a < b, 0 if a == b, 1 if a > b, and ok=false if either is invalid.
func CompareSemver(a, b string) (int, bool) {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < 4; i++ {
		if pa.nums[i] < pb.nums[i] {
			return -1, true
		}
		if pa.nums[i] > pb.nums[i] {
			return 1, true
		}
	}
	switch {
	case len(pa.pre) == 0 && len(pb.pre) == 0:
		return 0, true
	case len(pa.pre) == 0:
		return 1, true
	case len(pb.pre) == 0:
		return -1, true
	default:
		return comparePrerelease(pa.pre, pb.pre), true
	}
}

// IsNewer returns true iff candidateTag parses as a strictly newer version than currentVersion.
func IsNewer(candidateTag, currentVersion string) bool {
	cmp, ok := CompareSemver(candidateTag, currentVersion)
	return ok && cmp > 0
}

func isHorizontalRule(line string) bool {
	if len(line) < 3 {
		return false
	}
	var ch byte
	count := 0
	for i := 0; i < len(line); i++ {
		b := line[i]
		if b == ' ' || b == '\t' {
			continue
		}
		if b != '-' && b != '*' && b != '_' {
			return false
		}
		if ch == 0 {
			ch = b
		} else if b != ch {
			return false
		}
		count++
	}
	return count >= 3
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
}

// SummarizeNotes extracts up to maxLines concise plain-text lines from Markdown release notes.
func SummarizeNotes(body string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	normalized := strings.ReplaceAll(body, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, maxLines)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || isHorizontalRule(line) {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "changelog.md") || strings.Contains(lower, "full changelog") || strings.Contains(line, "完整更新日志") {
			continue
		}
		isHeading := strings.HasPrefix(line, "#")
		line = strings.TrimLeft(line, "#")
		line = strings.TrimSpace(line)
		for _, prefix := range []string{"- ", "* ", "+ ", "> ", "• "} {
			if strings.HasPrefix(line, prefix) {
				line = strings.TrimSpace(line[len(prefix):])
				break
			}
		}
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "__", "")
		line = strings.ReplaceAll(line, "`", "")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if isHeading {
			firstTok := strings.Fields(line)[0]
			if _, ok := parseSemver(firstTok); ok || strings.Contains(lower, "changelog") || strings.Contains(line, "更新日志") {
				continue
			}
		}
		out = append(out, "• "+truncateRunes(line, 96))
		if len(out) >= maxLines {
			break
		}
	}
	return strings.Join(out, "\n")
}

func sanitizeReleaseURL(rawURL string, isOfficialAPI bool) string {
	u := strings.TrimSpace(rawURL)
	if strings.HasPrefix(u, repoURLPrefix) {
		return u
	}
	if !isOfficialAPI && u != "" {
		if parsed, err := url.Parse(u); err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" {
			return u
		}
	}
	return ReleasesPageURL
}

func doReleaseFetch(ctx context.Context, apiURL string, proxyFn func(*http.Request) (*url.URL, error)) (ReleaseInfo, int, error) {
	tr := &http.Transport{
		Proxy:                 proxyFn,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return ReleaseInfo{}, 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "HD2-Strain-Lab/"+Current)

	resp, err := client.Do(req)
	if err != nil {
		return ReleaseInfo{}, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ReleaseInfo{}, resp.StatusCode, fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return ReleaseInfo{}, resp.StatusCode, err
	}
	if len(raw) > maxResponseBytes {
		return ReleaseInfo{}, resp.StatusCode, fmt.Errorf("GitHub Release 响应体超过限制")
	}

	var info ReleaseInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return ReleaseInfo{}, resp.StatusCode, err
	}
	return info, resp.StatusCode, nil
}

// CheckLatestRelease fetches the latest GitHub Release and reports whether a newer
// stable release than Current is available.
// If apiURL is empty, LatestReleaseAPI is used.
// An optional upstreamProxyURL is tried first when non-empty, falling back once to
// environment proxy settings on transport failure.
func CheckLatestRelease(ctx context.Context, apiURL string, upstreamProxyURL ...string) (ReleaseInfo, bool, error) {
	targetURL := strings.TrimSpace(apiURL)
	isOfficial := false
	if targetURL == "" {
		targetURL = LatestReleaseAPI
		isOfficial = true
	} else if targetURL == LatestReleaseAPI {
		isOfficial = true
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultCheckTimeout)
		defer cancel()
	}

	var proxyRaw string
	if len(upstreamProxyURL) > 0 {
		proxyRaw = strings.TrimSpace(upstreamProxyURL[0])
	}

	var (
		info   ReleaseInfo
		status int
		err    error
	)
	triedUpstream := false
	if proxyRaw != "" {
		if !strings.Contains(proxyRaw, "://") {
			proxyRaw = "http://" + proxyRaw
		}
		if parsed, parseErr := url.Parse(proxyRaw); parseErr == nil && parsed.Host != "" {
			triedUpstream = true
			info, status, err = doReleaseFetch(ctx, targetURL, http.ProxyURL(parsed))
		}
	}
	if !triedUpstream || (err != nil && status == 0 && ctx.Err() == nil) {
		info, _, err = doReleaseFetch(ctx, targetURL, http.ProxyFromEnvironment)
	}
	if err != nil {
		return ReleaseInfo{}, false, err
	}

	info.TagName = strings.TrimSpace(info.TagName)
	info.Name = strings.TrimSpace(info.Name)
	info.HTMLURL = sanitizeReleaseURL(info.HTMLURL, isOfficial)

	if info.Draft || info.Prerelease || info.TagName == "" {
		return info, false, nil
	}
	if !IsNewer(info.TagName, Current) {
		return info, false, nil
	}
	return info, true, nil
}
