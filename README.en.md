<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="internal/ui/static/Vistrel-Wordmark-dark.svg">
    <img src="internal/ui/static/Vistrel-Wordmark.svg" width="310" alt="Vistrel">
  </picture>
</p>

<p align="center"><strong>Choose the sites you index. Search Chinese and English pages offline.</strong></p>

<p align="center">
  <a href="README.md">简体中文</a> · English · <a href="docs/architecture.md">Architecture (中文)</a> · <a href="https://github.com/sinxy-sai/Vistrel/actions/workflows/ci.yml">Build status</a>
</p>

Vistrel is a self-hosted web search engine written in Go. Give it a list of URLs and it follows links, extracts text and stores the pages and their relationships in SQLite. Once indexed, you can search the collection and read snippets offline. Opening the original pages still requires a connection.

A single executable includes the crawler, indexer, web interface and JSON API. Use it to search a set of technical manuals, build a subject index or study how links affect ranking. The interface is currently in Chinese.

## Run your first search

Install Go 1.23 or later. The first build downloads dependencies.

```sh
git clone https://github.com/sinxy-sai/Vistrel.git
cd Vistrel
go run . serve
```

Open [the local search page](http://127.0.0.1:8080/). On first launch, Vistrel loads [115 directory entries](seeds/catalog.tsv) into `data/vistrel.db`. These entries include short descriptions and search aliases so you can try queries before crawling. The `serve` command does not crawl the web.

| Try | What to expect |
| --- | --- |
| `什么是黑洞` | Read an encyclopedia snippet about black holes |
| `GitHub 官网` | Prefer the official homepage |
| `site:nasa.gov 太阳系` | Restrict a solar system search to nasa.gov and its subdomains |
| `"machine learning"` | Match a phrase in order |
| `人工智能 机器学习` | Require both terms |
| `太阳系 -火星` | Exclude pages mentioning Mars |

Press `/` to focus the search box. Use the arrow keys and Enter to pick a suggestion. The page count in the top left opens a breakdown of directory entries, crawled pages and imported documents.

## Index your own sites

Leave the server running and open a second terminal in the project directory. This example starts with the [sample sites](seeds/start.txt), schedules up to 32 URLs with a maximum of four per host, and follows links one level deep.

```sh
go run . crawl -seeds seeds/start.txt -limit 32 -per-host 4 -depth 1
go run . stats
go run . search -size 3 "Python"
```

To select your own sources, pass a UTF-8 file to `-seeds`. Write one absolute HTTP(S) URL per line. Lines starting with `#` are comments. The crawler checks `robots.txt`, spaces requests per host and stays on seed hosts and their www counterparts by default. Reuse the same seed set and cross-site setting to resume pending work and refresh pages that are due.

<details>
<summary>Crawler settings and refresh policy</summary>

| Flag | Default | Effect |
| --- | --- | --- |
| `-seeds` | Built-in directory | A [smaller example](seeds/sample.txt) is also available |
| `-limit` | `30` | Scheduled URLs per run including failures and skips. Redirects and robots checks may add requests |
| `-depth` | `1` | Seeds start at depth zero |
| `-per-host` | `8` | Maximum scheduled URLs per host |
| `-workers` | `4` | Concurrent workers. Requests to a single host run serially |
| `-delay` | `1.5s` | Pause between requests per host, at least one second |
| `-refresh` | `24h` | Interval before a successful URL becomes eligible again |
| `-external` | `false` | Allow links to hosts outside the seed set |

Successful crawls replace the title and description for that URL while preserving search aliases. Temporary failures keep existing content. Explicit indexing restrictions remove the entry. The pending count includes discovered URLs beyond the current depth.

Searches can run during a crawl. Run crawl, import and rank jobs one at a time per database. Use `go run . crawl -h` for the complete list of flags.

</details>

## How a link makes a page searchable

In the [two-document example](examples/pages.jsonl), the first page links to an article titled 《潮汐》 (Tides) using the text “海洋能量” (ocean energy). The phrase appears nowhere in the article itself. Import both pages into a separate index and search for the phrase.

```sh
go run . import -db data/demo.db -catalog=false -file examples/pages.jsonl
go run . search -db data/demo.db -catalog=false "海洋能量"
```

The result includes 《潮汐》 because Vistrel indexes **incoming anchor text** against the destination page. SQLite FTS5 retrieves matching documents, BM25 measures textual relevance and PageRank contributes a link-based score. Matching titles and homepage intent can also lift a result.

Each completed crawl or import updates the link graph. Run `go run . rank` to recompute rankings for the default database. The [architecture notes](docs/architecture.md) cover field weights, scoring and limitations in Chinese.

<details>
<summary>Import your own JSON Lines file</summary>

Write one object per line with a `url` and `title`. Optional fields include `body`, `summary`, `keywords`, `nosnippet` and `links`. Set `kind` to `site`, `knowledge` or `web`. Imports update existing records by URL and commit in batches of 100.

</details>

## Query the API

The server listens on `127.0.0.1:8080` by default. All endpoints below accept GET requests and return JSON. Crawling and imports are local CLI operations.

| Endpoint | Response |
| --- | --- |
| [`/api/search?q=Python`](http://127.0.0.1:8080/api/search?q=Python) | Titles, links, snippets, sources, scores and PageRank. Accepts `kind`, `page` and `size` |
| [`/api/suggest?q=py`](http://127.0.0.1:8080/api/suggest?q=py) | Up to six title suggestions |
| [`/api/stats`](http://127.0.0.1:8080/api/stats) | Counts for pages, hosts, links, sources and pending URLs |
| [`/healthz`](http://127.0.0.1:8080/healthz) | Database connectivity |

Choose `all`, `knowledge`, `site` or `web` for `kind`. Pages start at 1 with 10 results by default and a maximum of 30. Every command accepts `-db`. To use only your own documents, start with a fresh database and pass `-catalog=false` to every command.

## Development and scope

```sh
go build -o vistrel .
go test ./...
go test -race ./...
go vet ./...
```

On Windows, use `go build -o vistrel.exe .`. A normal build needs only Go. The race detector also requires a supported C toolchain. Tests use temporary databases and simulated websites.

Vistrel is designed for personal and small, focused collections. Searches cover indexed documents only. The crawler parses static HTML without executing JavaScript. Respect site policies and content licenses, and keep databases and logs out of public repositories.

[MIT license](LICENSE) · [Brand assets](docs/brand/) · [Report an issue](https://github.com/sinxy-sai/Vistrel/issues)
