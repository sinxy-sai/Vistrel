// Package index owns the document repository, positional index and link graph.
package index

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/sinxy-sai/Vistrel/internal/weburl"
)

type Store struct{ DB *sql.DB }

type Page struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Body      string `json:"body"`
	Keywords  string `json:"keywords"`
	Kind      string `json:"kind"`
	NoSnippet bool   `json:"nosnippet"`
	Links     []Link `json:"links"`
}
type Link struct {
	URL  string `json:"url"`
	Text string `json:"text"`
}

const schema = `
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS pages (
 id INTEGER PRIMARY KEY, url TEXT UNIQUE NOT NULL, host TEXT NOT NULL,
 title TEXT NOT NULL, summary TEXT NOT NULL, body TEXT NOT NULL, keywords TEXT NOT NULL,
 kind TEXT NOT NULL, source TEXT NOT NULL, updated INTEGER NOT NULL, fingerprint BLOB NOT NULL,
 nosnippet INTEGER NOT NULL, authority REAL NOT NULL DEFAULT 0, anchors TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS host_idx ON pages(host);
CREATE VIRTUAL TABLE IF NOT EXISTS terms USING fts5(
 title, address, summary, body, anchors, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER IF NOT EXISTS pages_deleted AFTER DELETE ON pages
 BEGIN DELETE FROM terms WHERE rowid=old.id; END;
CREATE TABLE IF NOT EXISTS links (
 src INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
 dst TEXT NOT NULL, anchor TEXT NOT NULL, PRIMARY KEY(src,dst)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS redirects (url TEXT PRIMARY KEY, target TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS frontier (
 batch TEXT NOT NULL, url TEXT NOT NULL, host TEXT NOT NULL, depth INTEGER NOT NULL,
 due INTEGER NOT NULL DEFAULT 0, failures INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'pending', detail TEXT NOT NULL DEFAULT '',
 etag TEXT NOT NULL DEFAULT '', modified TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(batch,url)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS frontier_due ON frontier(batch,depth,due);
`

func Open(file string) (*Store, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		return nil, err
	}
	path := filepath.ToSlash(abs)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	dsn := (&url.URL{Scheme: "file", Path: path}).String() + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if _, err = db.Exec("PRAGMA journal_mode=WAL;" + schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize repository: %w", err)
	}
	return &Store{db}, nil
}

// Clip truncates by Unicode code points, never by bytes.
func Clip(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

func classify(u *url.URL) string {
	host := u.Hostname()
	if strings.HasSuffix(host, ".wikipedia.org") || strings.HasSuffix(host, ".wiktionary.org") || host == "www.britannica.com" || host == "baike.baidu.com" || host == "plato.stanford.edu" || host == "mathworld.wolfram.com" {
		if u.Path != "/" {
			return "knowledge"
		}
	}
	if u.Path == "/" && u.RawQuery == "" {
		return "site"
	}
	return "web"
}

func writeTerms(tx *sql.Tx, id int64, p Page, anchors string) error {
	addr, _ := url.PathUnescape(p.URL)
	if _, err := tx.Exec("DELETE FROM terms WHERE rowid=?", id); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO terms(rowid,title,address,summary,body,anchors) VALUES(?,?,?,?,?,?)`,
		id, tokens(p.Title+" "+p.Keywords), tokens(addr), tokens(p.Summary), tokens(p.Body), tokens(anchors))
	return err
}

func save(tx *sql.Tx, p Page, source string) error {
	u, err := weburl.Parse(p.URL, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", p.URL, err)
	}
	p.URL = u.String()
	p.Title = Clip(strings.TrimSpace(p.Title), 240)
	if p.Title == "" {
		return errors.New("page title required")
	}
	p.Summary = Clip(strings.TrimSpace(p.Summary), 600)
	p.Body = Clip(strings.TrimSpace(p.Body), 60000)
	p.Keywords = Clip(p.Keywords, 500)
	if p.Kind == "" {
		p.Kind = classify(u)
	}
	if p.Kind != "knowledge" && p.Kind != "site" && p.Kind != "web" {
		return errors.New("unknown page kind")
	}
	// Very short or empty bodies (e.g. homepages with JS shells) are not
	// reliable evidence that two different sites are mirrors.
	content := p.Body
	if len(content) < 160 {
		content = p.URL
	}
	sum := sha256.Sum256([]byte(content))
	var id int64
	var anchors string
	err = tx.QueryRow(`INSERT INTO pages(url,host,title,summary,body,keywords,kind,source,updated,fingerprint,nosnippet)
	VALUES(?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(url) DO UPDATE SET title=excluded.title,summary=excluded.summary,body=excluded.body,
	keywords=excluded.keywords,kind=excluded.kind,source=excluded.source,updated=excluded.updated,
	fingerprint=excluded.fingerprint,nosnippet=excluded.nosnippet
	RETURNING id,anchors`, p.URL, u.Hostname(), p.Title, p.Summary, p.Body, p.Keywords, p.Kind, source, time.Now().Unix(), sum[:], p.NoSnippet).Scan(&id, &anchors)
	if err != nil {
		return err
	}
	if err = writeTerms(tx, id, p, anchors); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM links WHERE src=?", id); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM redirects WHERE url=?", p.URL); err != nil {
		return err
	}
	for _, link := range p.Links {
		target, e := weburl.Parse(link.URL, u)
		if e != nil || target.String() == p.URL {
			continue
		}
		if _, err = tx.Exec("INSERT OR IGNORE INTO links VALUES (?,?,?)", id, target.String(), Clip(link.Text, 120)); err != nil {
			return err
		}
	}
	return nil
}

// Load commits a batch atomically. A named bootstrap runs once so a restart
// never resurrects a removed URL or replaces a crawled page with a seed.
func (s *Store) Load(ctx context.Context, pages []Page, bootstrap bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	source := "import"
	if bootstrap {
		res, err := tx.Exec("INSERT OR IGNORE INTO meta VALUES('catalog-v1','1')")
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		source = "catalog"
	}
	for _, p := range pages {
		if bootstrap {
			u, err := weburl.Parse(p.URL, nil)
			if err != nil {
				return err
			}
			var yes bool
			if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pages WHERE url=?)", u.String()).Scan(&yes); err != nil {
				return err
			}
			if yes {
				continue
			}
		}
		if err = save(tx, p, source); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateCrawl shares the frontier transaction. An interrupted batch can
// never acknowledge a URL before the index and outgoing links are durable.
func UpdateCrawl(tx *sql.Tx, request string, p *Page, removeURL string) error {
	if removeURL != "" {
		if _, err := tx.Exec("DELETE FROM redirects WHERE url=? OR target=?", request, removeURL); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM pages WHERE url IN (?,?)", request, removeURL)
		return err
	}
	if p == nil {
		return nil
	}
	// Keep curated bilingual aliases when replacing an initial directory entry.
	var keywords, kind, title, source string
	err := tx.QueryRow(`SELECT keywords,kind,title,source FROM pages WHERE url IN (?,?) AND keywords<>'' ORDER BY length(keywords) DESC LIMIT 1`, request, p.URL).Scan(&keywords, &kind, &title, &source)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		p.Keywords = keywords
		if source == "catalog" && !strings.Contains(strings.ToLower(p.Title), strings.ToLower(title)) {
			p.Keywords += " " + title
		}
		p.Kind = kind
	}
	if p.URL != request {
		if _, err = tx.Exec("DELETE FROM pages WHERE url=?", request); err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT OR REPLACE INTO redirects VALUES(?,?)", request, p.URL); err != nil {
			return err
		}
	}
	return save(tx, *p, "crawl")
}

type Stats struct {
	Pages   int `json:"pages"`
	Hosts   int `json:"hosts"`
	Crawled int `json:"crawled"`
	Catalog int `json:"catalog"`
	Links   int `json:"links"`
	Pending int `json:"pending"`
}

func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.DB.QueryRowContext(ctx, `SELECT count(*),count(DISTINCT host),count(*) FILTER(WHERE source='crawl'),
	count(*) FILTER(WHERE source='catalog'),(SELECT count(*) FROM links),
	(SELECT count(*) FROM frontier WHERE status='pending') FROM pages`).Scan(&st.Pages, &st.Hosts, &st.Crawled, &st.Catalog, &st.Links, &st.Pending)
	return st, err
}
