// Vistrel is a single-node search engine. The HTTP server is read-only:
// crawling, importing and graph rebuilds are explicit local commands.
package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sinxy-sai/Vistrel/internal/crawl"
	"github.com/sinxy-sai/Vistrel/internal/index"
	"github.com/sinxy-sai/Vistrel/internal/ui"
)

//go:embed seeds/catalog.tsv
var catalog string

func directory() ([]index.Page, error) {
	r := csv.NewReader(strings.NewReader(catalog))
	r.Comma = '\t'
	r.Comment = '#'
	r.FieldsPerRecord = 5
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var pages []index.Page
	for _, row := range records {
		pages = append(pages, index.Page{Kind: row[0], URL: row[1], Title: row[2], Keywords: row[3], Summary: row[4]})
	}
	return pages, nil
}

func readLines(file string, consume func(string) error) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 4<<20)
	line := 0
	for scan.Scan() {
		line++
		s := strings.TrimSpace(strings.TrimPrefix(scan.Text(), "\ufeff"))
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if err = consume(s); err != nil {
			return fmt.Errorf("%s line %d: %w", file, line, err)
		}
	}
	return scan.Err()
}

func serve(ctx context.Context, addr string, s *index.Store) error {
	server := http.Server{
		Addr: addr, Handler: ui.Handler(s), ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	shut := make(chan struct{})
	go func() {
		defer close(shut)
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(timeout)
	}()
	log.Printf("Vistrel · http://%s", addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-shut
	return nil
}

func execute(ctx context.Context, args []string) error {
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	db := fs.String("db", "data/vistrel.db", "SQLite index path")
	bootstrap := fs.Bool("catalog", true, "initialize the built-in directory once")
	var addr, file string
	var c crawl.Config
	var q index.Query
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: vistrel [serve|crawl|import|rank|stats|search] [flags]")
		fmt.Fprintln(os.Stderr, cmd, "flags:")
		fs.PrintDefaults()
	}
	switch cmd {
	case "serve":
		fs.StringVar(&addr, "addr", "127.0.0.1:8080", "HTTP listen address")
	case "crawl":
		fs.StringVar(&file, "seeds", "", "text file with one URL per line (default: built-in catalog)")
		fs.IntVar(&c.Limit, "limit", 30, "maximum URL attempts in this run")
		fs.IntVar(&c.PerHost, "per-host", 8, "maximum scheduled URLs per host")
		fs.IntVar(&c.Depth, "depth", 1, "maximum link depth from a seed")
		fs.IntVar(&c.Workers, "workers", 4, "number of network workers")
		fs.DurationVar(&c.Delay, "delay", 1500*time.Millisecond, "minimum pause per host")
		fs.DurationVar(&c.Refresh, "refresh", 24*time.Hour, "time until a successful URL is due again")
		fs.BoolVar(&c.External, "external", false, "follow links beyond seed hosts")
	case "import":
		fs.StringVar(&file, "file", "", "UTF-8 JSON Lines document file")
	case "search":
		fs.StringVar(&q.Kind, "kind", "all", "all, knowledge, site, web")
		fs.IntVar(&q.Page, "page", 1, "result page")
		fs.IntVar(&q.Size, "size", 10, "page size")
	case "stats", "rank":
	default:
		fs.Usage()
		return fmt.Errorf("unknown command %q", cmd)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cmd != "search" && fs.NArg() != 0 {
		return errors.New("unexpected argument: " + fs.Arg(0))
	}
	if cmd == "crawl" && c.Delay < time.Second {
		return errors.New("use at least 1s between requests")
	}
	pages, err := directory()
	if err != nil {
		return err
	}
	s, err := index.Open(*db)
	if err != nil {
		return err
	}
	defer s.DB.Close()
	if *bootstrap {
		if err = s.Load(ctx, pages, true); err != nil {
			return err
		}
	}
	printJSON := json.NewEncoder(os.Stdout)
	switch cmd {
	case "serve":
		return serve(ctx, addr, s)
	case "search":
		q.Text = strings.Join(fs.Args(), " ")
		res, err := s.Search(ctx, q)
		if err != nil {
			return err
		}
		return printJSON.Encode(res)
	case "crawl":
		if file == "" {
			for _, p := range pages {
				c.Seeds = append(c.Seeds, p.URL)
			}
		} else {
			err = readLines(file, func(line string) error { c.Seeds = append(c.Seeds, line); return nil })
			if err != nil {
				return err
			}
		}
		c.Log = func(state, raw, detail string) { log.Printf("%-10s %s %s", state, raw, detail) }
		report, err := crawl.Run(ctx, s, c)
		if err != nil {
			return err
		}
		if err = printJSON.Encode(report); err != nil {
			return err
		}
		if len(report) == 1 && report["failed"] > 0 {
			return errors.New("all requests failed; see crawl log")
		}
	case "import":
		var docs []index.Page
		flush := func() error {
			if len(docs) == 0 {
				return nil
			}
			err := s.Load(ctx, docs, false)
			docs = nil
			return err
		}
		err = readLines(file, func(line string) error {
			var page index.Page
			if err := json.Unmarshal([]byte(line), &page); err != nil {
				return err
			}
			docs = append(docs, page)
			if len(docs) == 100 {
				return flush()
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err = flush(); err != nil {
			return err
		}
		if err = s.Rank(ctx); err != nil {
			return err
		}
	case "rank":
		if err = s.Rank(ctx); err != nil {
			return err
		}
	}
	stats, err := s.Stats(ctx)
	if err != nil {
		return err
	}
	return printJSON.Encode(stats)
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := execute(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
