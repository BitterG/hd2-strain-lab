package version

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurrentMatchesMygoJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json failed: %v", err)
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("parse mygo.json failed: %v", err)
	}
	if meta.Version != Current {
		t.Fatalf("version mismatch: mygo.json has %q, internal/version.Current has %q", meta.Version, Current)
	}
	if Tag != "v"+Current {
		t.Fatalf("expected Tag=%q, got %q", "v"+Current, Tag)
	}
}

func TestCompareSemverAndIsNewer(t *testing.T) {
	cases := []struct {
		a, b    string
		wantCmp int
		wantOK  bool
		isNewer bool
	}{
		{"v1.6.1", "1.6.0", 1, true, true},
		{"1.7.0", "v1.6.0", 1, true, true},
		{"v2.0.0", "1.6.0", 1, true, true},
		{"v1.6.0", "1.6.0", 0, true, false},
		{"v1.6", "1.6.0", 0, true, false},
		{"v1.6.0+build.1", "1.6.0", 0, true, false},
		{"v1.5.1", "1.6.0", -1, true, false},
		{"v1.6.0-rc.1", "1.6.0", -1, true, false},
		{"v1.6.0", "1.6.0-rc.1", 1, true, true},
		{"v1.6.1-beta.2", "v1.6.1-beta.1", 1, true, true},
		{"v1.6.1-beta.10", "v1.6.1-beta.2", 1, true, true},
		{"v1.6.0.1", "v1.6.0", 1, true, true},
		{"nightly", "1.6.0", 0, false, false},
		{"v1", "1.6.0", 0, false, false},
		{"v1.6.0-", "1.6.0", 0, false, false},
	}
	for _, tc := range cases {
		cmp, ok := CompareSemver(tc.a, tc.b)
		if ok != tc.wantOK || cmp != tc.wantCmp {
			t.Errorf("CompareSemver(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, cmp, ok, tc.wantCmp, tc.wantOK)
		}
		if got := IsNewer(tc.a, tc.b); got != tc.isNewer {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.isNewer)
		}
	}
}

func TestSummarizeNotes(t *testing.T) {
	body := `## v1.7.0 (2026-12-20)

- **新增全星系临时战备快捷组**：一键下发常用秃鹫组合
- 修复高分屏侧栏缩放偏移
- 第三条不应出现在 2 行摘要中

---
完整更新日志见 [CHANGELOG.md](https://github.com/BitterG/hd2-strain-lab/blob/main/CHANGELOG.md)`

	got := SummarizeNotes(body, 2)
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %q", len(lines), got)
	}
	if !strings.Contains(lines[0], "新增全星系临时战备快捷组") {
		t.Errorf("unexpected line 0: %q", lines[0])
	}
	if !strings.Contains(lines[1], "修复高分屏侧栏缩放偏移") {
		t.Errorf("unexpected line 1: %q", lines[1])
	}
	if strings.Contains(got, "CHANGELOG") || strings.Contains(got, "第三条") {
		t.Errorf("unexpected extra content in summary: %q", got)
	}
}

func TestCheckLatestRelease(t *testing.T) {
	serveJSON := func(t *testing.T, status int, payload any) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept") != "application/vnd.github+json" {
				t.Errorf("missing GitHub Accept header: %q", r.Header.Get("Accept"))
			}
			if !strings.HasPrefix(r.Header.Get("User-Agent"), "HD2-Strain-Lab/") {
				t.Errorf("unexpected User-Agent: %q", r.Header.Get("User-Agent"))
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if payload != nil {
				_ = json.NewEncoder(w).Encode(payload)
			}
		}))
	}

	t.Run("newer release detected", func(t *testing.T) {
		srv := serveJSON(t, http.StatusOK, ReleaseInfo{
			TagName: "v99.0.0",
			Name:    "HD2 Strain Lab v99.0.0",
			Body:    "- 修复已知问题",
			HTMLURL: "https://github.com/BitterG/hd2-strain-lab/releases/tag/v99.0.0",
		})
		defer srv.Close()

		info, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !hasUpdate {
			t.Fatalf("expected hasUpdate=true, got false (info=%+v)", info)
		}
		if info.TagName != "v99.0.0" || info.HTMLURL != "https://github.com/BitterG/hd2-strain-lab/releases/tag/v99.0.0" {
			t.Fatalf("unexpected info: %+v", info)
		}
	})

	t.Run("equal version not newer", func(t *testing.T) {
		srv := serveJSON(t, http.StatusOK, ReleaseInfo{
			TagName: Tag,
			HTMLURL: ReleasesPageURL,
		})
		defer srv.Close()

		_, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if hasUpdate {
			t.Fatalf("expected hasUpdate=false for current version %s", Tag)
		}
	})

	t.Run("older version not newer", func(t *testing.T) {
		srv := serveJSON(t, http.StatusOK, ReleaseInfo{
			TagName: "v1.5.1",
		})
		defer srv.Close()

		_, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if hasUpdate {
			t.Fatalf("expected hasUpdate=false for older version")
		}
	})

	t.Run("draft and prerelease ignored", func(t *testing.T) {
		for _, tc := range []ReleaseInfo{
			{TagName: "v1.9.0", Draft: true},
			{TagName: "v1.9.0", Prerelease: true},
		} {
			srv := serveJSON(t, http.StatusOK, tc)
			_, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL)
			srv.Close()
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if hasUpdate {
				t.Fatalf("expected draft/prerelease %+v to be ignored", tc)
			}
		}
	})

	t.Run("unsafe html_url sanitized", func(t *testing.T) {
		srv := serveJSON(t, http.StatusOK, ReleaseInfo{
			TagName: "v99.0.0",
			HTMLURL: "javascript:alert(1)",
		})
		defer srv.Close()

		info, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL)
		if err != nil || !hasUpdate {
			t.Fatalf("expected update without error, got hasUpdate=%v err=%v", hasUpdate, err)
		}
		if info.HTMLURL != ReleasesPageURL {
			t.Fatalf("expected sanitized URL %q, got %q", ReleasesPageURL, info.HTMLURL)
		}
	})

	t.Run("http error returns error", func(t *testing.T) {
		srv := serveJSON(t, http.StatusForbidden, map[string]string{"message": "rate limit"})
		defer srv.Close()

		_, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL)
		if err == nil {
			t.Fatalf("expected error on HTTP 403")
		}
		if hasUpdate {
			t.Fatalf("expected hasUpdate=false on error")
		}
	})

	t.Run("bad upstream proxy falls back cleanly", func(t *testing.T) {
		srv := serveJSON(t, http.StatusOK, ReleaseInfo{
			TagName: "v99.0.1",
			HTMLURL: "https://github.com/BitterG/hd2-strain-lab/releases/tag/v99.0.1",
		})
		defer srv.Close()

		info, hasUpdate, err := CheckLatestRelease(context.Background(), srv.URL, "http://127.0.0.1:1")
		if err != nil || !hasUpdate || info.TagName != "v99.0.1" {
			t.Fatalf("expected fallback to succeed, got info=%+v hasUpdate=%v err=%v", info, hasUpdate, err)
		}
	})
}
