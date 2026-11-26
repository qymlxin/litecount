# LiteCount API 接口契约文档

本文档描述 `litecount` 暴露的所有 HTTP 接口。默认路由前缀为 `/api/s`（可通过 `config.toml` 中的 `server.api_prefix` 修改）。

---

## 接口总览

| Method | Path | 说明 |
| :--- | :--- | :--- |
| `POST` | `/api/s/hit` | 上报一次页面访问并返回最新全站及单页 PV/UV |
| `GET` | `/api/s/overview` | 一次性获取全站 PV/UV、热门榜、冷门榜及各页面 PV 映射 |
| `GET` | `/api/s/health` | 健康检查（校验 SQLite 连通性） |
| `GET` | `/api/s/sdk.js` | 获取内置原生 JS SDK（支持 ETag / 304） |
| `OPTIONS` | `/api/s/hit` `/api/s/overview` | CORS 预检响应 |

---

## 1. `POST /api/s/hit` — 上报页面访问

上报一次页面访问事件。正常情况下原子累加统计值，并返回最新的全站及当前页统计；对于 Bot、预取请求或处于冷却窗内的重复刷新，**同样返回 `200 OK` 与当前最新计数**，确保前端展示不中断。

### 请求头

- **可选** `Content-Type: application/json`
- **条件必需** `Origin`：当服务端配置了 `security.allowed_origins` 时必填，且必须匹配白名单；若同时携带 `Sec-Fetch-Site`，其值必须为 `same-origin`、`same-site` 或 `cross-site`。
- **反代建议** `X-Real-IP`（或 `security.ip_header` 指定头）：由 Nginx 注入真实客户端 IP。
- **可选** `User-Agent`：用于 Bot 识别与简化浏览器指纹（为空会被判定为 Bot，不累加计数）。

### Request JSON（上限 1024 字节）

```json
{
  "path": "/posts/example/"
}
```

服务端会对 `path` 执行归一化：URL Decode → 去除 `#fragment` 与 `?query` → 合并连续 `//` → 除根路径 `/` 与 `.html`/`.htm` 外统一补全尾斜杠 → 拒绝 `..`、反斜杠 `\`、控制字符及超过 256 字节的路径。

### Response JSON（`200 OK`）

```json
{
  "site_pv": 2899,
  "site_uv": 1139,
  "page_pv": 91,
  "page_uv": 48
}
```

### 状态码与边界行为

| 场景 | HTTP 状态码 | 响应体 / 行为 |
| :--- | :--- | :--- |
| 有效访问（非冷却期、非 Bot/预取） | `200 OK` | 事务更新 `site_stats`/`page_stats`/`site_visitors`/`page_visitors`/`daily_stats`，返回最新计数 |
| 命中冷却窗（默认 15m 内同访客同页面） | `200 OK` | 不写库、不累加，返回当前已有计数 |
| Bot `User-Agent` 或空 `User-Agent` | `200 OK` | 不写库、不累加，返回当前已有计数 |
| `Sec-Purpose` / `Purpose` / `X-Purpose` / `X-Moz` 含 `prefetch`/`prerender`/`preview` | `200 OK` | 不写库、不累加，返回当前已有计数 |
| JSON 语法错误、多余尾部内容或非 `/` 开头/含 `..` 的非法路径 | `400 Bad Request` | `{"error":"..."}` |
| 请求体超过 1024 字节 | `413 Request Entity Too Large` | `{"error":"request body too large"}` |
| `security.allowed_origins` 开启且 `Origin` 不在白名单，或 `Sec-Fetch-Site` 非法 | `403 Forbidden` | `{"error":"origin not allowed"}` |
| `manifest.strict = true` 且路径既非 `/` 也不在清单/前缀白名单中 | `403 Forbidden` | `{"error":"path not allowed"}` |
| 触发单 IP 令牌桶限流 | `429 Too Many Requests` | `Retry-After: 1`，`{"error":"rate limit exceeded"}` |

### `curl` 验证示例

> **注意**：`curl` 默认的 `User-Agent` 会被内置 Bot 过滤器识别从而跳过累加；如需验证真实计数累加，请显式传入浏览器 `User-Agent`（以及配置 `security.allowed_origins` 时传入 `Origin`）。

```bash
curl -i -X POST http://127.0.0.1:8088/api/s/hit \
  -H "Content-Type: application/json" \
  -H "X-Real-IP: 203.0.113.10" \
  -H "User-Agent: Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/126.0.0.0 Safari/537.36" \
  -d '{"path":"/posts/hello/"}'
```

---

## 2. `GET /api/s/overview` — 全站概览与榜单

一次性返回全站总 PV/UV、热门榜（`hot`）、冷门榜（`cold`）及各符合条件页面的 PV 映射表（`pages`）。响应由 `atomic.Pointer` 预序列化缓存（默认 TTL 30s），缓存命中时零数据库查询。

### Query 参数

| 参数 | 类型 | 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `hot` | int (`>= 0`) | `ranking.hot_limit`（默认 `5`） | 热门榜最大返回条数，超过 `ranking.max_rank_limit`（默认 `50`）时截断至上限 |
| `cold` | int (`>= 0`) | `ranking.cold_limit`（默认 `5`） | 冷门榜最大返回条数，超过 `ranking.max_rank_limit` 时截断至上限 |

### Response JSON（`200 OK`）

```json
{
  "site_pv": 2899,
  "site_uv": 1139,
  "hot": [
    { "path": "/posts/a/", "title": "文章标题 A", "pv": 91, "uv": 48 }
  ],
  "cold": [
    { "path": "/posts/b/", "title": "文章标题 B", "pv": 2, "uv": 2 }
  ],
  "pages": {
    "/posts/a/": 91,
    "/posts/b/": 2
  }
}
```

### 边界行为与状态码

- **配置了 `manifest.path` 时**：仅从清单内文章生成 `hot`/`cold`/`pages`，并附带 `title`；已从清单删除的文章自动退出榜单与 `pages`；
- **未配置 `manifest.path` 时**：从 `page_stats` 按 `manifest.allowed_path_prefixes`（默认 `["/posts/"]`）筛选文章，`title` 字段省略；
- **文章数量不足时的去重规则**：`hot` 仅包含 `pv > 0` 的文章（按 `pv DESC, uv DESC, path ASC`）；`cold` 自动排除已进入 `hot` 的文章（按 `pv ASC, uv ASC, path ASC`）。若文章总数少于 `hot + cold`，`cold` 只返回剩余可用文章（甚至为空数组 `[]`），绝不重复出现；当 `ranking.cold_include_zero = false`（默认）时，`pv == 0` 的新文章也不会进入 `cold`；
- **`hot` / `cold` 参数非合法非负整数**：返回 `400 Bad Request` (`{"error":"invalid hot parameter"}`)；
- **Origin 校验**：若启用 `security.allowed_origins` 且请求携带不在白名单内的 `Origin`，返回 `403 Forbidden`；未携带 `Origin`（如 curl 或服务端预渲染调用）允许访问；
- **限流**：超过限流阈值返回 `429 Too Many Requests`。

### `curl` 验证示例

```bash
curl -s "http://127.0.0.1:8088/api/s/overview?hot=5&cold=5" | jq .
```

---

## 3. `GET /api/s/health` — 健康检查

检查 SQLite 数据库连接是否可用（执行 `SELECT 1;`）。

- **健康（`200 OK`）**：`{"status":"ok"}`
- **数据库不可用（`503 Service Unavailable`）**：`{"status":"error","error":"database unavailable"}`

### `curl` 验证示例

```bash
curl -i http://127.0.0.1:8088/api/s/health
```

---

## 4. `GET /api/s/sdk.js` — 前端声明式 SDK

返回内嵌的原生 JS SDK 文件（`Content-Type: application/javascript; charset=utf-8`），附带 `ETag` 与 `Cache-Control: public, max-age=3600`。客户端携带匹配的 `If-None-Match` 时返回 `304 Not Modified`。

### `curl` 验证示例

```bash
curl -I http://127.0.0.1:8088/api/s/sdk.js
```
