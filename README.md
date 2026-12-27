<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="internal/ui/static/Vistrel-Wordmark-dark.svg">
    <img src="internal/ui/static/Vistrel-Wordmark.svg" width="310" alt="Vistrel">
  </picture>
</p>

<p align="center"><strong>自己选择收录的网站，在本机搜索中英文网页。</strong></p>

<p align="center">
  简体中文 · <a href="README.en.md">English</a> · <a href="docs/architecture.md">架构与排序</a> · <a href="https://github.com/sinxy-sai/Vistrel/actions/workflows/ci.yml">构建状态</a>
</p>

Vistrel 是一个用 Go 编写的单机搜索引擎。给它一份网址列表，它会沿链接发现网页，把标题、正文和链接关系存进 SQLite。索引建好后，断网也能搜索和阅读摘要。打开原网页仍需网络连接。

爬虫、索引、搜索界面和 JSON API 都在同一个可执行文件里。你可以用它检索常读的技术文档、建立一个主题百科，或研究一条链接怎样影响搜索排名。

## 运行第一次搜索

安装 Go 1.23 或更高版本。首次构建需要联网下载依赖。

```sh
git clone https://github.com/sinxy-sai/Vistrel.git
cd Vistrel
go run . serve
```

打开 [本机搜索页](http://127.0.0.1:8080/)。首次启动时，Vistrel 会把 [115 条内置目录记录](seeds/catalog.tsv)写入 `data/vistrel.db`。这些记录包含预写简介和检索别名，方便你在第一次抓取前试搜。单独运行 `serve` 不会启动爬虫。

| 试着输入 | 预期结果 |
| --- | --- |
| `什么是黑洞` | 阅读百科摘要，查看来源 |
| `GitHub 官网` | 优先显示网站首页 |
| `site:nasa.gov 太阳系` | 只看 nasa.gov 及其子域名下的页面 |
| `"machine learning"` | 按原词序匹配短语 |
| `人工智能 机器学习` | 同时包含两个关键词 |
| `太阳系 -火星` | 排除包含“火星”的结果 |

按 `/` 聚焦搜索框，用方向键和回车选择联想词。点击首页左上角的收录数量，可以查看哪些内容来自内置目录、网页抓取或本地导入。

## 收录你选择的网站

保持搜索服务运行，在项目目录打开第二个终端。下面的命令会从[示例站点](seeds/start.txt)出发，最多调度 32 个网址，每个主机最多 4 个，跟进一层链接。

```sh
go run . crawl -seeds seeds/start.txt -limit 32 -per-host 4 -depth 1
go run . stats
go run . search -size 3 "Python"
```

把 `-seeds` 换成自己的 UTF-8 文本文件即可自选站点。每行写一个完整的 HTTP(S) 网址，以 `#` 开头的行会被忽略。爬虫检查 `robots.txt`，按主机限速，默认只跟进种子主机及对应的 www 地址。相同种子和跨站设置共用持久队列，再次执行时会继续处理未完成或已到期的网址。

<details>
<summary>抓取参数和更新策略</summary>

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-seeds` | 内置目录 | 也可使用[小样本](seeds/sample.txt) |
| `-limit` | `30` | 本轮最多调度的网址数，含失败和跳过的任务。跳转与 robots 请求另计 |
| `-depth` | `1` | 种子为第 0 层 |
| `-per-host` | `8` | 每个主机的调度上限 |
| `-workers` | `4` | 并发工作协程数，同主机请求串行 |
| `-delay` | `1.5s` | 同主机请求间隔，至少 1 秒 |
| `-refresh` | `24h` | 成功抓取后再次到期的间隔 |
| `-external` | `false` | 开启后允许跟进其他主机的链接 |

成功抓取会更新同一网址的目录简介和标题，并保留检索别名。网络故障时保留旧内容，明确禁止收录的页面会从索引中移除。`pending` 也计算已发现但超过当前深度的地址。

同一个库可以一边查询一边抓取。请依次运行抓取、导入和重排任务，避免多个进程同时写入。查看全部选项可运行 `go run . crawl -h`。

</details>

## 一条链接如何让网页被搜到

[示例数据](examples/pages.jsonl)中，第一篇文档用“海洋能量”这四个字链接到《潮汐》。《潮汐》的标题和正文都没有这个短语。把两篇文档导入一个独立的索引，再搜索这四个字。

```sh
go run . import -db data/demo.db -catalog=false -file examples/pages.jsonl
go run . search -db data/demo.db -catalog=false "海洋能量"
```

结果会包含《潮汐》。Vistrel 把其他页面指向它的**链接文字**也编入索引。查询时，SQLite FTS5 找出匹配文档，BM25 衡量文本相关性，PageRank 提供链接权重。标题和官网命中也会影响最终顺序。

每轮抓取或导入完成后都会更新链接图。运行 `go run . rank` 可单独重算默认库的排名。[架构文档](docs/architecture.md)列出了字段权重、计算公式和实现边界。

<details>
<summary>导入自己的 JSON Lines 文件</summary>

每行一个 JSON 对象，必填字段为 `url` 和 `title`。可选字段包括 `body`、`summary`、`keywords`、`nosnippet` 和 `links`。用 `kind` 指定 `site`、`knowledge` 或 `web`。同一网址会更新原记录，每 100 条提交一次。

</details>

<details>
<summary>导入自己的 JSON Lines 文件</summary>

每行一个 JSON 对象，必填字段为 `url` 和 `title`。可选字段包括 `body`、`summary`、`keywords`、`nosnippet` 和 `links`。用 `kind` 指定 `site`、`knowledge` 或 `web`。同一网址会更新原记录，每 100 条提交一次。

</details>

## 接入自己的应用

服务默认只监听 `127.0.0.1:8080`。以下接口均接受 GET 请求并返回 JSON。抓取和导入只通过本机命令执行。

| 接口 | 返回内容 |
| --- | --- |
| [`/api/search?q=Python`](http://127.0.0.1:8080/api/search?q=Python) | 标题、链接、摘要、来源、得分及 PageRank。支持 `kind`、`page` 和 `size` |
| [`/api/suggest?q=py`](http://127.0.0.1:8080/api/suggest?q=py) | 最多 6 条标题建议 |
| [`/api/stats`](http://127.0.0.1:8080/api/stats) | 页面、主机、链接、来源和队列统计 |
| [`/healthz`](http://127.0.0.1:8080/healthz) | 数据库连接状态 |

`kind` 可选 `all`、`knowledge`、`site` 或 `web`。页码从 1 开始，每页默认 10 条，最多 30 条。每个命令都支持 `-db`。如果只想搜索自有数据，请创建新库，并始终传入 `-catalog=false`。

## 开发与使用范围

```sh
go build -o vistrel .
go test ./...
go test -race ./...
go vet ./...
```

Windows 下可用 `go build -o vistrel.exe .`。常规构建无需 C 编译器，竞态检测需要可用的 C 工具链。测试使用临时数据库和模拟网页。

Vistrel 适合个人和小型专题库。搜索范围限于已收录的内容，爬虫只解析静态 HTML。请遵守站点的访问规则和内容授权，并将运行数据库与日志保留在本地。

[MIT 许可证](LICENSE) · [品牌资源](docs/brand/) · [反馈问题](https://github.com/sinxy-sai/Vistrel/issues)
