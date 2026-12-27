package crawl

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sinxy-sai/Vistrel/internal/index"
)

// Serve in memory, preserving real public-looking URLs in the frontier and
// keeping the production dialer and its address restrictions unchanged.
type fixture func(http.ResponseWriter, *http.Request)

func (fn fixture) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	fn(w, req)
	return w.Result(), nil
}
func mock(fn fixture) *fetcher {
	hc := client()
	hc.Transport = fn
	return &fetcher{client: hc, allowed: func(u *url.URL) bool { return u.Hostname() == "guide.test" }}
}
func store(t *testing.T) *index.Store {
	t.Helper()
	s, err := index.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	return s
}

func TestFrontierResumeAndPolicies(t *testing.T) {
	ctx := context.Background()
	s := store(t)
	var lock sync.Mutex
	hits := map[string]int{}
	server := func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		if !strings.Contains(r.UserAgent(), agent) || r.Host != "guide.test" {
			t.Error(r.Host, r.UserAgent())
		}
		hits[r.URL.Path]++
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /private\n")
		case "/":
			fmt.Fprint(w, `<title>Guide</title><meta name="description" content="标题">
			<script>secret</script><nav>menu</nav><p>文档</p>
			<a href="/article?utm_medium=ref#intro">星空地图</a><a href="/article">again</a>
			<a href="/private">private</a><a href="/ignored" rel="nofollow">ignore</a>
			<a href="/hidden">hidden</a><a href="/pic.png">photo</a>
			<a href="https://external.test/">offsite</a><a href="/jump">jump</a>`)
		case "/article":
			fmt.Fprint(w, `<title>Article</title><p>这里有行星</p><a href="/later">深一层</a>`)
		case "/hidden":
			w.Header().Set("X-Robots-Tag", "noindex, nofollow")
			fmt.Fprint(w, `<title>Removed</title><a href="/ignored">ignore</a>`)
		case "/jump":
			http.Redirect(w, r, "https://external.test/go", 302)
		case "/later":
			fmt.Fprint(w, `<p>更多资料</p>`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}
	cfg := Config{Seeds: []string{"https://guide.test/"}, Limit: 1, Workers: 3, PerHost: 8, Depth: 1, Refresh: time.Hour}
	r, err := run(ctx, s, cfg, mock(server))
	if err != nil || r["indexed"] != 1 {
		t.Fatal(r, err)
	}
	cfg.Limit = 15
	r, err = run(ctx, s, cfg, mock(server))
	if err != nil || r["indexed"] != 1 || r["noindex"] != 1 || r["blocked"] != 1 || r["skipped"] != 1 {
		t.Fatal(r, err)
	}
	if hits["/robots.txt"] != 2 || hits["/"] != 1 || hits["/article"] != 1 || hits["/later"] != 0 {
		t.Fatal(hits)
	}
	st, err := s.Stats(ctx)
	if err != nil || st.Crawled != 2 || st.Pending != 1 {
		t.Fatal(st, err)
	}
	res, err := s.Search(ctx, index.Query{Text: "行星", Page: 1, Size: 5})
	if err != nil || res.Total != 1 || res.Items[0].Title != "Article" {
		t.Fatal(res, err)
	}
	cfg.Depth = 2
	if r, err = run(ctx, s, cfg, mock(server)); err != nil || r["indexed"] != 1 || hits["/later"] != 1 {
		t.Fatal(r, hits, err)
	}
	if r, err = run(ctx, s, cfg, mock(server)); err != nil || len(r) != 0 {
		t.Fatal(r, err)
	}
}

func TestRefreshAndRemoval(t *testing.T) {
	ctx := context.Background()
	s := store(t)
	cfg := Config{Seeds: []string{"https://guide.test/"}, Limit: 1, Workers: 1, PerHost: 1, Refresh: time.Hour}
	for i, want := range []string{"indexed", "unchanged", "failed", "removed"} {
		f := mock(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/robots.txt" {
				w.WriteHeader(404)
				return
			}
			if i > 0 && r.Header.Get("If-None-Match") != `"one"` {
				t.Error("missing validator", i)
			}
			switch i {
			case 0:
				w.Header().Set("ETag", `"one"`)
				fmt.Fprint(w, "<html><title>Cache</title><body>cached</body></html>")
			case 1:
				w.WriteHeader(304)
			case 2:
				w.Header().Set("Retry-After", "300")
				w.WriteHeader(503)
			case 3:
				w.WriteHeader(410)
			}
		})
		if _, err := s.DB.Exec("UPDATE frontier SET due=0"); err != nil {
			t.Fatal(err)
		}
		before := time.Now()
		r, err := run(ctx, s, cfg, f)
		if err != nil || r[want] != 1 {
			t.Fatal(i, r, err)
		}
		if i == 2 {
			var due int64
			if err = s.DB.QueryRow("SELECT due FROM frontier").Scan(&due); err != nil || due < before.Add(300*time.Second).Unix() {
				t.Fatal(due, err)
			}
		}
		found, err := s.Search(ctx, index.Query{Text: "cached", Page: 1, Size: 1})
		if err != nil || (found.Total == 1) != (i != 3) {
			t.Fatal(i, found, err)
		}
	}
}

func TestRedirectAndBodyLimits(t *testing.T) {
	for name, path := range map[string]string{"unsafe": "/redir", "robots-error": "/err", "too-large": "/big", "cross-origin": "/external"} {
		t.Run(name, func(t *testing.T) {
			f := mock(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/robots.txt" {
					if path == "/err" {
						w.WriteHeader(503)
					} else {
						w.WriteHeader(404)
					}
					return
				}
				switch r.URL.Path {
				case "/redir":
					http.Redirect(w, r, "http://127.0.0.1/", 302)
				case "/external":
					http.Redirect(w, r, "https://other.test/", 301)
				case "/big":
					io.WriteString(w, strings.Repeat("a", maxHTML+1))
				default:
					t.Fatal("unpermitted request", r.URL)
				}
			})
			res := f.fetch(context.Background(), job{url: "https://guide.test" + path})
			if res.status != "failed" && res.status != "skipped" {
				t.Fatal(res)
			}
		})
	}
}
func TestHTMLExtraction(t *testing.T) {
	base, _ := url.Parse("https://guide.test/")
	p, d, err := extract(strings.NewReader(`<title>A &amp; B</title><base href="/docs/">
	<meta name=robots content="nosnippet"><nav>Do not index</nav>
	<h1>中文</h1><p>地球是<span>太阳系</span>中的行星。</p><script>danger</script>
	<a href="read#p">阅读</a><a href="/ignore" rel="ugc">其他</a>`), base, nil)
	if err != nil || p.Title != "A & B" || !d.nosnippet || !p.NoSnippet || len(p.Links) != 1 || p.Links[0].URL != "https://guide.test/docs/read" || strings.Contains(p.Body, "danger") || strings.Contains(p.Body, "Do not") || !strings.Contains(p.Body, "地球是太阳系中的行星") {
		t.Fatal(p, d, err)
	}
}

func TestRedirectToNoIndex(t *testing.T) {
	ctx := context.Background()
	s := store(t)
	first := "https://guide.test/"
	if err := s.Load(ctx, []index.Page{{URL: first, Title: "Old"}, {URL: first + "target", Title: "New"}}, false); err != nil {
		t.Fatal(err)
	}
	f := mock(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.WriteHeader(404)
		case "/":
			http.Redirect(w, r, "/target", 301)
		case "/target":
			fmt.Fprint(w, `<html><meta name="robots" content="noindex"><p>Unlisted</p></html>`)
		default:
			t.Fatal(r.URL)
		}
	})
	cfg := Config{Seeds: []string{first}, Limit: 1, Workers: 1, PerHost: 1, Refresh: time.Hour}
	if r, err := run(ctx, s, cfg, f); err != nil || r["noindex"] != 1 {
		t.Fatal(r, err)
	}
	if st, err := s.Stats(ctx); err != nil || st.Pages != 0 {
		t.Fatal(st, err)
	}
}
