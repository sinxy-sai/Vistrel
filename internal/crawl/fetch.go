package crawl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html/charset"

	"github.com/sinxy-sai/Vistrel/internal/index"
	"github.com/sinxy-sai/Vistrel/internal/weburl"
)

const agent = "VistrelBot"
const userAgent = agent + "/0.1 (+https://github.com/sinxy-sai/Vistrel)"
const maxHTML = 4 << 20

var errBlocked = errors.New("robots.txt disallows this URL")

// Resolve and dial the same checked IP. Do not use HTTP_PROXY, or allow
// net/http to follow a redirect without repeating scope and robots checks.
func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	last := errors.New("no public address")
	for _, ip := range ips {
		if !weburl.Public(ip) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

func client() *http.Client {
	return &http.Client{
		Timeout: 18 * time.Second,
		Transport: &http.Transport{
			DialContext: publicDial, MaxIdleConns: 20, MaxConnsPerHost: 1,
			IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 7 * time.Second,
			ResponseHeaderTimeout: 12 * time.Second, MaxResponseHeaderBytes: 128 << 10,
			ForceAttemptHTTP2: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type policy struct {
	rules   *robotstxt.RobotsData
	err     error
	expires time.Time
}
type hostState struct {
	sync.Mutex
	next     time.Time
	policies map[string]policy
}
type fetcher struct {
	client  *http.Client
	delay   time.Duration
	allowed func(*url.URL) bool
	hosts   sync.Map
}
type response struct {
	code   int
	header http.Header
	data   []byte
}
type outcome struct {
	status, detail string
	page           *index.Page
	links          []index.Link
	removeURL      string
	etag, modified string
	retry          time.Duration
}

func retryAfter(s string) time.Duration {
	if n, err := strconv.ParseInt(s, 10, 32); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(s); err == nil {
		return max(time.Duration(0), time.Until(t))
	}
	return 0
}

// Called with the per-host lock held. Space requests, including robots.txt,
// from the previous response; do not hold up a worker on a long cooldown.
func (f *fetcher) request(ctx context.Context, h *hostState, u *url.URL, j job, limit int) (response, error) {
	var r response
	if wait := time.Until(h.next); wait > 0 {
		if wait > 30*time.Second {
			return r, errors.New("host cooldown")
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-timer.C:
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return r, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.8")
	if j.etag != "" {
		req.Header.Set("If-None-Match", j.etag)
	}
	if j.modified != "" {
		req.Header.Set("If-Modified-Since", j.modified)
	}
	resp, err := f.client.Do(req)
	defer func() {
		p := h.policies[u.Scheme]
		delay := f.delay
		if p.rules != nil {
			delay = max(delay, p.rules.FindGroup(agent).CrawlDelay)
		}
		if r.code == 429 || r.code == 503 {
			delay = max(delay, 30*time.Second, retryAfter(r.header.Get("Retry-After")))
		}
		h.next = time.Now().Add(delay)
	}()
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	r.code, r.header = resp.StatusCode, resp.Header
	if r.code != 200 {
		return r, nil
	}
	r.data, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if len(r.data) > limit {
		return r, errors.New("response exceeds byte limit")
	}
	return r, err
}

func (f *fetcher) robots(ctx context.Context, h *hostState, u *url.URL) (*robotstxt.RobotsData, error) {
	target := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/robots.txt"}
	for range 6 {
		r, err := f.request(ctx, h, target, job{}, 512<<10)
		if err != nil {
			return nil, err
		}
		switch r.code {
		case 404, 410:
			return robotstxt.FromBytes(nil)
		case 200:
			return robotstxt.FromBytes(r.data)
		case 301, 302, 303, 307, 308:
			previousScheme := target.Scheme
			target, err = weburl.Parse(r.header.Get("Location"), target)
			if err != nil || target.Host != u.Host || previousScheme == "https" && target.Scheme != "https" {
				return nil, errors.New("unsafe robots.txt redirect")
			}
		default:
			return nil, fmt.Errorf("robots.txt HTTP %d", r.code)
		}
	}
	return nil, errors.New("too many robots.txt redirects")
}

func (f *fetcher) get(ctx context.Context, u *url.URL, j job) (response, error) {
	raw, _ := f.hosts.LoadOrStore(u.Hostname(), &hostState{policies: map[string]policy{}})
	h := raw.(*hostState)
	h.Lock()
	defer h.Unlock()
	p := h.policies[u.Scheme]
	if time.Now().After(p.expires) {
		p.rules, p.err = f.robots(ctx, h, u)
		p.expires = time.Now().Add(12 * time.Hour)
		if p.err != nil {
			p.expires = time.Now().Add(5 * time.Minute)
		}
		if p.rules != nil {
			h.next = h.next.Add(max(time.Duration(0), p.rules.FindGroup(agent).CrawlDelay-f.delay))
		}
		h.policies[u.Scheme] = p
	}
	if p.err != nil {
		return response{}, p.err
	}
	if !p.rules.TestAgent(u.RequestURI(), agent) {
		return response{}, errBlocked
	}
	return f.request(ctx, h, u, j, maxHTML)
}

func failed(err error) outcome {
	return outcome{status: "failed", detail: index.Clip(err.Error(), 300)}
}

func (f *fetcher) fetch(ctx context.Context, j job) outcome {
	u, err := weburl.Parse(j.url, nil)
	if err != nil {
		return failed(err)
	}
	for range 6 {
		if !f.allowed(u) {
			return outcome{status: "skipped", detail: "outside seed hosts"}
		}
		r, err := f.get(ctx, u, j)
		if errors.Is(err, errBlocked) {
			return outcome{status: "blocked", detail: err.Error(), removeURL: u.String()}
		}
		if err != nil {
			return failed(err)
		}
		switch r.code {
		case 301, 302, 303, 307, 308:
			u, err = weburl.Parse(r.header.Get("Location"), u)
			if err != nil {
				return failed(err)
			}
			j.etag, j.modified = "", ""
			continue
		case 304:
			return outcome{status: "unchanged", etag: j.etag, modified: j.modified}
		case 404, 410:
			return outcome{status: "removed", removeURL: u.String(), detail: fmt.Sprintf("HTTP %d", r.code)}
		case 200:
		default:
			out := failed(fmt.Errorf("HTTP %d", r.code))
			out.retry = retryAfter(r.header.Get("Retry-After"))
			return out
		}
		ct := r.header.Get("Content-Type")
		if ct == "" {
			ct = http.DetectContentType(r.data)
		}
		mt, _, _ := mime.ParseMediaType(ct)
		if mt != "text/html" && mt != "application/xhtml+xml" {
			return outcome{status: "skipped", detail: "unsupported content type"}
		}
		reader, err := charset.NewReader(bytes.NewReader(r.data), ct)
		if err != nil {
			return failed(err)
		}
		page, d, err := extract(reader, u, r.header.Values("X-Robots-Tag"))
		if err != nil {
			return failed(err)
		}
		if d.noindex {
			return outcome{status: "noindex", removeURL: u.String(), links: page.Links}
		}
		if page.Body == "" && page.Summary == "" {
			return outcome{status: "skipped", detail: "empty page"}
		}
		out := outcome{status: "indexed", page: &page, links: page.Links}
		if u.String() == j.url {
			out.etag = r.header.Get("ETag")
			out.modified = r.header.Get("Last-Modified")
		}
		return out
	}
	return failed(errors.New("too many redirects"))
}
