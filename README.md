<p align="center"><img src="internal/ui/static/icon.svg" width="85" alt=""></p>

# Vistrel

**一个可以在笔记本上运行的中英文网页搜索引擎。** 输入「什么是黑洞」阅读百科摘要，输入「GitHub 官网」找网站入口。你可以自己选择要收录的站点，沿网页链接扩展索引，检查每条结果的来源。

Vistrel 用 Go 实现爬虫、索引和排序，用原生 JavaScript 实现搜索页。界面、115 条起始目录和纯 Go SQLite 驱动一起编进程序。查询只访问当前实例的数据库，无需搜索 API、浏览器驱动或独立数据库服务。

## 快速开始

安装 Go 1.23 或更新版本，建议使用受支持的稳定版。首次构建需要联网下载依赖。

```sh
gh repo clone sinxy-sai/Vistrel
cd Vistrel
go run . serve
```

打开 [本机搜索页](http://127.0.0.1:8080/)。首次启动会初始化 `data/vistrel.db`，之后可离线搜索。点击左上角的收录页数，查看主机、链接、队列和数据来源。

| 输入 | 用途 |
| --- | --- |
| `什么是黑洞` | 读百科摘要，点击标题打开原网页 |
| `GitHub 官网` | 优先显示站点入口 |
| `人工智能 机器学习` | 同时包含两个关键词 |
| `"machine learning"` | 按词序匹配连续短语 |
| `site:wikipedia.org 宇宙` | 只搜索该域名和子域名 |
| `太阳系 -火星` | 排除出现指定词的结果 |

按 `/` 聚焦搜索框，使用方向键和回车选择建议。结果页可以在全部、百科、网站之间切换，也可以复制地址分享同一实例中的查询。

## 把公开网页加入索引

保持搜索服务运行，在同一目录的另一个终端执行下列命令。

```sh
go run . crawl -seeds seeds/start.txt -limit 32 -depth 1 -per-host 4
go run . stats
go run . search -size 3 "Python"
```

[起始列表](seeds/start.txt)包含科学、文化与开发文档网站。也可以使用[小样本](seeds/sample.txt)，或自己写一个 UTF-8 文件，每行一个完整的 HTTP(S) 地址，`#` 开头为注释。省略 `-seeds` 时使用[内置目录](seeds/catalog.tsv)中的网址。

同一组种子和相同的 `-external` 设置共用一个持久队列。再次运行即继续处理未完成或已到期的网址。只启动 `serve` 不会自动访问外部站点。每轮完成后自动重算链接权重，也可运行 `go run . rank` 单独重算。

| 抓取选项 | 默认值 | 含义 |
| --- | --- | --- |
| `-limit` | 30 | 每轮最多调度的网址数，含失败与跳过。robots 和跳转可产生额外请求 |
| `-depth` | 1 | 种子为第 0 层，值为 1 时还处理直接出链 |
| `-per-host` | 8 | 同一主机每轮最多调度的网址数 |
| `-workers` | 4 | 网络工作协程数，同主机请求串行 |
| `-delay` | 1.5s | 同一主机两次请求之间的间隔，命令行下限 1 秒 |
| `-refresh` | 24h | 本轮成功处理后，下次可再次抓取的间隔 |
| `-external` | false | 默认仅在种子主机和对应的 www 主机间跟进，开启后可跨站 |

爬虫遵守站点抓取规则。网络故障、站点屏蔽或页面声明不收录都会影响结果。设置抓取范围前，请确认站点规则、授权和访问负载。`pending` 包含已发现但超过当前深度的地址。

### 目录和数据来源

- **内置目录**使用项目编写的简介和中英文检索别名。条目提供真实网址，不代表目标站点当前可达。
- **网页抓取**使用抓取时提取的标题、描述和正文。成功抓取后会替换同一网址的目录内容，保留检索别名。
- **本地导入**适用于已有授权的百科数据、知识库或自己的站点。导入时按 URL 更新，每 100 条提交一次。

每个命令都支持 `-db` 和 `-catalog=false`。若想完全使用自己的数据，请指定新的数据库文件，并在后续命令中也传入 `-catalog=false`。它只控制目录初始化，已有记录会保留。

```sh
go run . import -db data/custom.db -catalog=false -file examples/pages.jsonl
go run . search -db data/custom.db -catalog=false "海洋能量"
go run . serve -db data/custom.db -catalog=false -addr 127.0.0.1:8090
```

[JSON Lines 示例](examples/pages.jsonl)中每行是一篇文档。`url` 和 `title` 必填，`kind` 可为 `site`、`knowledge`、`web`。可选字段包括 `body`、`summary`、`keywords`、`nosnippet` 和 `links`。示例中的「海洋能量」只出现在入链的锚文本里，可以用它验证链接索引。

## 从抓取到返回结果

```mermaid
flowchart LR
    Seeds[种子网址] --> Queue[(持久抓取队列)]
    Queue --> Fetch[主机调度与 robots 检查]
    Fetch --> Parser[解析 HTML]
    Parser -->|发现链接| Queue
    Parser --> Store[(网页库)]
    Import[JSONL 导入] --> Store
    Store --> FTS[(FTS5 倒排索引)]
    Store --> Graph[链接图]
    Graph -->|入链锚文本| FTS
    Graph --> Rank[PageRank]
    Query[用户查询] --> FTS
    FTS --> Score[BM25 与查询意图排序]
    Rank --> Score
    Score --> Results[去重、摘要、分页]
```

架构参考 [Brin 和 Page 的早期 Google 论文](https://research.google/pubs/the-anatomy-of-a-large-scale-hypertextual-web-search-engine/)中关于链接图、锚文本和倒排索引的设计，以及 [Google 公开介绍的抓取、索引与结果服务流程](https://developers.google.com/search/docs/fundamentals/how-search-works)。Vistrel 的实现和权重由本项目定义。详见[架构与运行边界](docs/architecture.md)。

## HTTP 接口

接口均为只读 GET，返回 JSON。服务默认监听回环地址，抓取和写入只通过本机命令执行。

| 路径 | 功能 |
| --- | --- |
| [`/api/search?q=Python`](http://127.0.0.1:8080/api/search?q=Python) | `kind=all/knowledge/site/web`，`page` 从 1 开始，`size` 默认为 10，最大 30 |
| [`/api/suggest?q=py`](http://127.0.0.1:8080/api/suggest?q=py) | 最多 6 条标题建议 |
| [`/api/stats`](http://127.0.0.1:8080/api/stats) | 已收录页数、主机数、来源分布、出链和待处理地址 |
| [`/healthz`](http://127.0.0.1:8080/healthz) | 检查数据库连接 |

搜索响应包含 `query`、`page`、`size`、`total`、`ms`、`highlights`、`items`。结果项给出网址、标题、摘要、来源、更新时间、综合分数和 PageRank。评分只用于同一次查询内的比较。

## 开发和验证

```sh
go build -o vistrel .
go test ./...
go test -race ./...
go vet ./...
```

Windows 用户可执行 `go build -o vistrel.exe .`。常规构建无需 C 编译器，竞态检测依赖本机支持的 C 工具链。测试使用临时数据库和内存 HTTP 站点，运行时不访问外部网页。

当前版本适合个人、研究和小规模垂直搜索。它只覆盖已收录的内容，处理静态 HTML，尚未实现 JavaScript 渲染、分布式分片或全网实时检索。请把数据库、抓取日志和自有数据留在本地。项目代码采用 [MIT 许可证](LICENSE)，第三方网页内容的权利归各自权利人所有。
