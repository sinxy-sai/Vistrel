package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sinxy-sai/Vistrel/internal/index"
	"github.com/sinxy-sai/Vistrel/internal/ui"
)

func TestCatalogAndAPI(t *testing.T) {
	s, err := index.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	pages, err := directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Load(context.Background(), pages, true); err != nil {
		t.Fatal(err)
	}
	st, err := s.Stats(context.Background())
	if err != nil || st.Catalog != len(pages) {
		t.Fatalf("bad or duplicate seed: %v %v", st, err)
	}
	h := ui.Handler(s)
	get := func(path string, code int) string {
		t.Helper()
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest("GET", path, nil))
		if res.Code != code || res.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("%s: %d %s", path, res.Code, res.Body)
		}
		return res.Body.String()
	}
	for _, path := range []string{"/", "/search", "/app.js", "/style.css", "/icon.svg", "/landscape.js", "/healthz", "/api/stats"} {
		if get(path, 200) == "" {
			t.Error(path)
		}
	}
	for _, path := range []string{"/", "/search"} {
		html := get(path, 200)
		for _, asset := range []string{"/favicon.svg", "/favicon.ico", "/Vistrel-Wordmark.svg"} {
			if !strings.Contains(html, asset) {
				t.Errorf("%s missing %s", path, asset)
			}
		}
	}
	for _, path := range []string{"/Vistrel-Wordmark.svg", "/Vistrel-Wordmark-dark.svg", "/favicon.svg"} {
		if !strings.HasPrefix(get(path, 200), "<svg") {
			t.Errorf("%s is not an SVG", path)
		}
	}
	if !strings.HasPrefix(get("/favicon.ico", 200), "\x00\x00\x01\x00") {
		t.Error("invalid ICO header")
	}
	if get("/icon.svg", 200) != get("/favicon.svg", 200) {
		t.Error("legacy icon does not match current favicon")
	}
	for _, path := range []string{"/api/search", "/api/search?q=ok&page=0", "/api/search?q=x&size=50", "/api/search?q=test&kind=bad"} {
		get(path, 400)
	}
	get("/api/crawl", 404)
	get("/data/vistrel.db", 404)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/search", nil))
	if rec.Code != 405 {
		t.Fatal(rec.Code)
	}
	for _, tc := range []struct{ q, host string }{
		{"什么是黑洞", "zh.wikipedia.org"}, {"机器学习", "zh.wikipedia.org"}, {"GitHub 官网", "github.com"}, {"Python官网", "www.python.org"}, {"site:nasa.gov 太阳系", "science.nasa.gov"},
	} {
		var res index.Results
		if err = json.Unmarshal([]byte(get("/api/search?q="+url.QueryEscape(tc.q), 200)), &res); err != nil || len(res.Items) == 0 || res.Items[0].Host != tc.host {
			t.Errorf("%q: %+v %v", tc.q, res, err)
		}
	}
	if !strings.Contains(get("/api/suggest?q=git", 200), "GitHub") {
		t.Error("missing suggestion")
	}
}

func TestImportCommand(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	file, db := filepath.Join(dir, "pages.jsonl"), filepath.Join(dir, "index.db")
	data := "\ufeff# example\n" + `{"title":"百科入口","url":"https://guide.test/","links":[{"url":"/sun","text":"太阳资料"}]}
{"title":"恒星","url":"https://guide.test/sun","body":"太阳是离地球最近的恒星。","kind":"knowledge"}`
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := execute(ctx, []string{"import", "-file", file, "-db", db, "-catalog=false"}); err != nil {
		t.Fatal(err)
	}
	s, err := index.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	st, err := s.Stats(ctx)
	if err != nil || st.Pages != 2 || st.Catalog != 0 || st.Links != 1 {
		t.Fatal(st, err)
	}
	r, err := s.Search(ctx, index.Query{Text: "太阳资料", Page: 1, Size: 1})
	if err != nil || r.Total != 1 || r.Items[0].Title != "恒星" || r.Items[0].Source != "import" {
		t.Fatal(r, err)
	}
}
