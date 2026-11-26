# LiteCount

**LiteCount** 是一个独立、极简、轻量、安全、统计精准的静态网站 PV/UV 访问统计微服务。单二进制部署（纯 Go + SQLite WAL），零 Redis、零外部数据库、零 CGO 依赖，适用于 Hugo、Hexo、Astro、VitePress、Jekyll 等任何静态站点。

---

## 核心特性

- **零外部依赖部署**：基于 `modernc.org/sqlite`（WAL 模式）与标准库 `net/http`（Go 1.22+ 路由），无 Redis/MySQL/PostgreSQL，macOS 可直接交叉编译 `linux/amd64` 单二进制。
- **现代协议与隐私友好**：采用 `POST + JSON` 上报替代老旧 `Referer` 推断与 `JSONP`，彻底规避 Safari/Firefox/移动端丢失 Referer 以及 CSRF/XSS 隐患；无 Cookie，访客 IP 经 `HMAC-SHA256(STATS_SALT, ip|simplifiedUA)` 脱敏后落库。
- **四重防刷与精准口径**：
  1. 路径归一化（URL Decode、去 query/fragment、合并斜杠、统一尾斜杠、防目录穿越与超长路径）；
  2. Bot UA 与浏览器 `Sec-Purpose`/`Purpose` 预取/预渲染过滤；
  3. 进程内并发安全 TTL 冷却窗（同一访客同页面冷却期内不重复计 PV）；
  4. 按真实 IP 令牌桶限流（`golang.org/x/time/rate`）与 `Origin` / `Sec-Fetch-Site` 来源校验。
- **零查询热点读缓存**：`GET /api/s/overview` 使用 `atomic.Pointer` 缓存预序列化后的 JSON `[]byte`，缓存命中时零 SQLite 查询、零重复 JSON 序列化。
- **可选内容清单白名单（Content Manifest）**：支持通过 `MANIFEST_PATH` 加载文章清单并按文件 `mtime`/大小热重载，热/冷榜直接返回文章标题、已下线文章自动剔除，可选严格模式拦截恶意脏路径落库。
- **极简声明式前端 SDK**：内置嵌入式 `web/sdk.js`（原生 JS 零依赖，体积 < 3KB），支持 `data-stat` / `data-stat-path` / `data-stat-list` 自动挂载、可见性触发（`visibilityState === "visible"`）与本地开发环境自动跳过上报。

---

## 系统架构

```text
  +--------------------+        HTTPS (same-origin /api/s/*)        +---------------------------+
  | Static Site + SDK  | -----------------------------------------> |  Nginx Reverse Proxy      |
  | (Hugo/Astro/etc.)  |                                            |  sets X-Real-IP           |
  +--------------------+                                            +-------------+-------------+
                                                                                  | HTTP 127.0.0.1:8088
                                                                                  v
  +-----------------------------------------------------------------------------------------------+
  | litecount (statsd single binary)                                                              |
  |                                                                                               |
  |  POST /api/s/hit      --> RateLimiter -> OriginCheck -> Normalize -> Bot/Prefetch -> Cooldown |
  |                                                                                |              |
  |                                                                                v              |
  |  GET  /api/s/overview --> RateLimiter -> atomic.Pointer[[]byte] Cache <-- SQLite (WAL, 1conn) |
  |                                                  ^                                            |
  |                                                  | hot-reload invalidate                      |
  |  GET  /api/s/health   --> SQLite Ping       Manifest Manager (mtime watcher)                  |
  |  GET  /api/s/sdk.js   --> Embedded web/sdk.js (ETag + Cache-Control)                          |
  +-----------------------------------------------------------------------------------------------+
```

---

## 本地快速启动

```bash
# 1. 配置必填环境变量（测试用随机盐值）
export STATS_SALT="dev-only-please-change-in-production-secret"

# 2. 启动服务（默认监听 127.0.0.1:8088，数据库 ./data/stats.db）
make run
```

运行测试与静态检查：

```bash
make vet
make test
```

交叉编译 Linux `amd64` 无 CGO 二进制：

```bash
make build-linux-amd64
```

---

## 环境变量配置表

| 变量名 | 类型 | 必填 | 默认值 | 取值示例 | 作用说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `STATS_SALT` | string | **是** | 无 | `9f8e7d6c5b4a...` | 访客标识 `HMAC-SHA256` 密钥，不可为空（建议 >= 16 字符） |
| `LISTEN_ADDR` | string | 否 | `127.0.0.1:8088` | `0.0.0.0:8088` | HTTP 监听地址与端口 |
| `API_PREFIX` | string | 否 | `/api/s` | `/api/c` | 所有 HTTP 接口的统一路由前缀（自动补全前导 `/` 并去除尾部 `/`） |
| `DB_PATH` | string | 否 | `./data/stats.db` | `/var/lib/litecount/stats.db` | SQLite 数据库文件路径（自动创建父目录，开启 WAL 模式） |
| `ALLOWED_ORIGINS` | string | 否 | `""`（不限制） | `https://blog.example.com,https://example.com` | 逗号分隔的允许来源白名单；配置后 `POST /hit` 严格校验 `Origin` 与 `Sec-Fetch-Site` |
| `IP_HEADER` | string | 否 | `X-Real-IP` | `CF-Connecting-IP` | 从反代请求头提取真实客户端 IP，缺失或非法时回退 `r.RemoteAddr` |
| `COOLDOWN_DURATION` | duration | 否 | `15m` | `10m` / `0s` | 同访客同页面防刷冷却窗口，设为 `0s` 关闭冷却 |
| `CACHE_TTL` | duration | 否 | `30s` | `1m` / `0s` | `GET /overview` 预序列化 JSON 缓存有效期，设为 `0s` 关闭缓存 |
| `MANIFEST_PATH` | string | 否 | `""`（未启用） | `/var/www/site/stats-manifest.json` | 可选内容清单 JSON 文件路径，用于榜单白名单过滤与附带文章标题 |
| `MANIFEST_RELOAD_INTERVAL` | duration | 否 | `2m` | `30s` | 检测 `MANIFEST_PATH` 文件 `mtime`/大小变化并热重载的周期（需 `> 0`） |
| `ALLOWED_PATH_PREFIXES` | string | 否 | `/posts/` | `/posts/,/notes/` | 未配置清单时榜单筛选允许的路径前缀；启用 `STRICT_MANIFEST=true` 且无清单时也作为写入白名单前缀 |
| `STRICT_MANIFEST` | bool | 否 | `false` | `true` | 严格模式：`POST /hit` 仅允许 `/` 及清单内路径（无清单时为 `ALLOWED_PATH_PREFIXES`）落库 |
| `HOT_LIMIT` | int | 否 | `5` | `10` | `GET /overview` 默认热门榜返回条数 |
| `COLD_LIMIT` | int | 否 | `5` | `5` | `GET /overview` 默认冷门榜返回条数 |
| `MAX_RANK_LIMIT` | int | 否 | `50` | `100` | `?hot=` / `?cold=` 查询参数允许的最大上限（若默认限额更大则自动提升） |
| `COLD_INCLUDE_ZERO` | bool | 否 | `false` | `true` | 配置清单时，冷门榜是否包含 PV 为 `0` 的新文章 |
| `RATE_LIMIT_RPS` | float64 | 否 | `3` | `5` | 单 IP 令牌桶平均每秒允许请求数（必须 `> 0`） |
| `RATE_LIMIT_BURST` | int | 否 | `10` | `20` | 单 IP 令牌桶突发容量（必须 `>= 1`） |

---

## 文档索引

- [API 接口契约文档](file:///Volumes/xiron/myself/go_projects/litecount/docs/API.md) — 请求/响应格式、状态码、边界行为与 `curl` 验证示例
- [静态站点接入指南](file:///Volumes/xiron/myself/go_projects/litecount/docs/INTEGRATION.md) — `sdk.js` 声明式接入、原生 `fetch` 对接最佳实践与 `MANIFEST_PATH` 规范
- [生产部署与运维手册](file:///Volumes/xiron/myself/go_projects/litecount/docs/DEPLOYMENT.md) — 交叉编译、`systemd`、Nginx 同域反代、热备份恢复与常见排查
