// Package crawl implements a bounded breadth-first crawler. One coordinator
// writes the frontier while network workers share per-host rate limits.
package crawl

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sinxy-sai/Vistrel/internal/index"
	"github.com/sinxy-sai/Vistrel/internal/weburl"
)

type Config struct {
	Seeds                          []string
	Limit, Depth, Workers, PerHost int
	Delay, Refresh                 time.Duration
	External                       bool
	Log                            func(status, raw, detail string)
}
type job struct {
	url, host, etag, modified string
	depth, failures           int
}
type report struct {
	j   job
	out outcome
}

func Run(ctx context.Context, s *index.Store, c Config) (map[string]int, error) {
	hc := client()
	defer hc.CloseIdleConnections()
	return run(ctx, s, c, &fetcher{client: hc, delay: c.Delay})
}

const enqueue = `INSERT INTO frontier(batch,url,host,depth) VALUES(?,?,?,?)
ON CONFLICT(batch,url) DO UPDATE SET depth=min(frontier.depth,excluded.depth)`

func run(ctx context.Context, s *index.Store, c Config, f *fetcher) (map[string]int, error) {
	if len(c.Seeds) == 0 || c.Depth < 0 || c.Depth > 10 || c.Limit < 1 || c.Limit > 100000 || c.Workers < 1 || c.Workers > 32 || c.PerHost < 1 || c.Refresh < time.Minute || c.Delay < 0 {
		return nil, errors.New("invalid crawl configuration (need seeds, depth 0–10, limit 1–100000, workers 1–32, positive per-host, refresh >=1m)")
	}
	hosts := map[string]bool{}
	seeds := map[string]string{}
	var keys []string
	for _, raw := range c.Seeds {
		u, err := weburl.Parse(raw, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", raw, err)
		}
		hosts[strings.TrimPrefix(u.Hostname(), "www.")] = true
		if _, ok := seeds[u.String()]; !ok {
			keys = append(keys, u.String())
		}
		seeds[u.String()] = u.Hostname()
	}
	f.allowed = func(u *url.URL) bool { return c.External || hosts[strings.TrimPrefix(u.Hostname(), "www.")] }
	sort.Strings(keys)
	batch := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%t\n%s", c.External, strings.Join(keys, "\n")))))
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, key := range keys {
		if _, err = tx.Exec(enqueue, batch, key, seeds[key], 0); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}

	summary := map[string]int{}
	counts := map[string]int{}
	start := time.Now().Unix()
	remaining := c.Limit
	for depth := 0; depth <= c.Depth && remaining > 0; depth++ {
		rows, err := s.DB.QueryContext(ctx, `SELECT url,host,etag,modified,failures FROM (
		 SELECT *,row_number() OVER(PARTITION BY host ORDER BY due,url) AS seq
		 FROM frontier WHERE batch=? AND depth=? AND due<=?
		) WHERE seq<=? ORDER BY seq,due,host,url`, batch, depth, start, c.PerHost)
		if err != nil {
			return summary, err
		}
		var jobs []job
		for rows.Next() && len(jobs) < remaining {
			j := job{depth: depth}
			if err = rows.Scan(&j.url, &j.host, &j.etag, &j.modified, &j.failures); err != nil {
				rows.Close()
				return summary, err
			}
			if counts[j.host] >= c.PerHost {
				continue
			}
			counts[j.host]++
			jobs = append(jobs, j)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return summary, err
		}
		if len(jobs) == 0 {
			continue
		}
		remaining -= len(jobs)
		if err = level(ctx, s, f, c, batch, jobs, summary); err != nil {
			return summary, err
		}
	}
	if len(summary) > 0 {
		return summary, s.Rank(ctx)
	}
	return summary, ctx.Err()
}

func level(parent context.Context, s *index.Store, f *fetcher, c Config, batch string, jobs []job, summary map[string]int) error {
	ctx, cancel := context.WithCancel(parent)
	ch := make(chan job, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)
	results := make(chan report, c.Workers)
	var wg sync.WaitGroup
	for range min(c.Workers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				if ctx.Err() != nil {
					return
				}
				r := report{j, f.fetch(ctx, j)}
				select {
				case results <- r:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	defer func() { cancel(); wg.Wait() }()
	for range jobs {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case r := <-results:
			if err := complete(ctx, s.DB, c, batch, f.allowed, r); err != nil {
				return err
			}
			summary[r.out.status]++
			if c.Log != nil {
				c.Log(r.out.status, r.j.url, r.out.detail)
			}
		}
	}
	return nil
}

func complete(ctx context.Context, db *sql.DB, c Config, batch string, allowed func(*url.URL) bool, r report) error {
	j, o := r.j, r.out
	failures, delay := 0, c.Refresh
	if o.status == "failed" {
		delay = max(time.Minute<<min(j.failures, 10), o.retry)
		failures = j.failures + 1
		o.etag, o.modified = j.etag, j.modified
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`UPDATE frontier SET due=?,failures=?,status=?,detail=?,etag=?,modified=? WHERE batch=? AND url=?`,
		time.Now().Add(delay).Unix(), failures, o.status, o.detail, o.etag, o.modified, batch, j.url)
	if err != nil {
		return err
	}
	if err = index.UpdateCrawl(tx, j.url, o.page, o.removeURL); err != nil {
		return err
	}
	for _, l := range o.links {
		u, err := weburl.Parse(l.URL, nil)
		if err != nil || !allowed(u) {
			continue
		}
		if _, err = tx.Exec(enqueue, batch, u.String(), u.Hostname(), j.depth+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}
