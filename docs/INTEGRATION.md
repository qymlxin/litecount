# LiteCount 外部静态站点接入指南

`litecount` 是完全独立于静态站生成器（Hugo / Hexo / Astro / VitePress / Jekyll 等）的统计微服务。推荐通过 Nginx 将静态站与 `litecount` 部署在同一域名下（例如 `https://example.com/api/s/`），可完全避免跨域预检和第三方 Cookie 拦截问题。

---

## 方式 A：使用内置 `sdk.js`（零配置声明式接入）

在站点模板中引入一行 `<script>`：

```html
<script defer src="/api/s/sdk.js"></script>
```

### 1. `<script>` 标签配置属性

| 属性 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `data-api-base` | 自动从 `src` 推导（去除 `/sdk.js`），回退 `/api/s` | 当 API 挂在独立子域或非标准路径时显式指定，例如 `https://stats.example.com/api/s` |
| `data-path` | `window.location.pathname` | 覆盖当前上报及匹配的页面路径 |
| `data-dev` | 空（本地跳过） | 本地预览 (`localhost` / `127.0.0.1` / `[::1]` / `file:`) 默认跳过 `POST /hit`。可选值：<br>- `readonly`：不上报 `hit`，但仍拉取 `/overview` 填充页面数字用于调试排版<br>- `skip`：显式禁止所有环境上报<br>- `force`：即使在 `localhost` 也强制上报 |
| `data-hot` | 空 | 传给 `GET /overview?hot=...` 的热门条数 |
| `data-cold` | 空 | 传给 `GET /overview?cold=...` 的冷门条数 |
| `data-timeout` | `3000` | 请求超时时间（毫秒），超时后静默中止不阻塞页面 |

### 2. HTML 声明式绑定属性

| DOM 属性 | 适用场景 | 行为说明 |
| :--- | :--- | :--- |
| `data-stat="site_pv"` | 任意页 | 填充全站总访问量 |
| `data-stat="site_uv"` | 任意页 | 填充全站总独立访客数 |
| `data-stat="page_pv"` | 文章页/当前页 | 填充当前页访问量 |
| `data-stat="page_uv"` | 文章页/当前页 | 填充当前页独立访客数 |
| `data-stat-path="/posts/foo/"` | 首页/归档/列表页 | 从 `/overview` 的 `pages` 映射中批量填充指定文章的 PV（找不到时填 `0`） |
| `data-stat-list="hot"` | 侧边栏/首页 | 渲染热门文章列表 |
| `data-stat-list="cold"` | 侧边栏/首页 | 渲染冷门文章列表 |

### 3. 自定义榜单渲染与事件钩子

默认情况下，`data-stat-list` 会在容器内安全生成 `<ul><li><a href="...">标题</a><span> PV</span></li></ul>`（使用 `textContent`，无 XSS 风险）。如需完全自定义 HTML 样式，可在引入 `sdk.js` 前定义 `window.LiteCountConfig.renderList`：

```html
<script>
  window.LiteCountConfig = {
    renderList: function (container, kind, items) {
      container.textContent = "";
      if (!items.length) return;
      const ul = document.createElement("ul");
      items.forEach(function (item) {
        const li = document.createElement("li");
        const a = document.createElement("a");
        a.href = item.path;
        a.textContent = item.title || item.path;
        const badge = document.createElement("small");
        badge.textContent = " (" + item.pv + " 次阅读)";
        li.appendChild(a);
        li.appendChild(badge);
        ul.appendChild(li);
      });
      container.appendChild(ul);
    }
  };
</script>
<script defer src="/api/s/sdk.js"></script>
```

此外，SDK 在请求成功后会在 `window` 上派发自定义事件：
- `litecount:hit`：`event.detail` 为 `{ site_pv, site_uv, page_pv, page_uv }`
- `litecount:overview`：`event.detail` 为完整 `overview` JSON

### 4. 页面接入示例

#### 文章详情页（仅发 1 次 `POST /hit` 完成上报与展示）

```html
<article>
  <h1>深入理解 Go 1.22 路由</h1>
  <p class="meta">
    本文阅读 <span data-stat="page_pv">-</span> · 访客 <span data-stat="page_uv">-</span>
  </p>
  <!-- 正文内容 -->
</article>

<footer>
  全站总访问 <span data-stat="site_pv">-</span> · 总访客 <span data-stat="site_uv">-</span>
</footer>

<script defer src="/api/s/sdk.js"></script>
```

#### 首页 / 文章列表页（带列表 PV 批量填充与冷热门榜）

```html
<section class="post-list">
  <div class="post-card">
    <a href="/posts/go-1-22/">深入理解 Go 1.22 路由</a>
    <span>阅读：<b data-stat-path="/posts/go-1-22/">-</b></span>
  </div>
  <div class="post-card">
    <a href="/posts/sqlite-wal/">SQLite WAL 实战</a>
    <span>阅读：<b data-stat-path="/posts/sqlite-wal/">-</b></span>
  </div>
</section>

<aside>
  <h3>热门文章</h3>
  <div data-stat-list="hot"></div>

  <h3>冷门遗珠</h3>
  <div data-stat-list="cold"></div>
</aside>

<footer>
  全站访问 <span data-stat="site_pv">-</span> · 访客 <span data-stat="site_uv">-</span>
</footer>

<script defer src="/api/s/sdk.js" data-hot="5" data-cold="5"></script>
```

> **本地预览提示**：开发预览时可临时加上 `data-dev="readonly"` 验证数字与榜单渲染而不产生脏数据。

---

## 方式 B：自行调用 API 对接（自定义前端逻辑）

如果您的主题已有前端状态管理，可直接用原生 `fetch` 对接：

1. **文章页**：
   - 检查 `document.visibilityState === "visible"`（若处于后台预打开标签页，监听一次 `visibilitychange` 后再发），且单次页面生命周期只触发一次；
   - 本地 `localhost` / `127.0.0.1` / `[::1]` 跳过上报；
   - 发送 `POST /api/s/hit` (`{"path": location.pathname}`)，使用返回结果一次性更新 `site_pv`、`site_uv`、`page_pv`、`page_uv`；
2. **首页 / 归档页**：
   - 如不需要把首页自身计入 PV，只请求一次 `GET /api/s/overview` 即可拿到 `site_pv`、`site_uv`、`hot`、`cold` 以及全部文章的 `pages` 映射；
   - 如首页也需要计入全站 PV，建议先发 `POST /api/s/hit`（`{"path":"/"}`）更新全站数字，再发 `GET /api/s/overview` 渲染列表阅读数与榜单；
3. **超时与降级**：
   - 使用 `AbortController` 控制 3 秒超时；
   - `catch` 中静默忽略错误，占位符保持 `-` 或隐藏统计模块，绝不影响正文阅读。

```js
async function reportPageHit(apiBase = "/api/s") {
  if (["localhost", "127.0.0.1", "::1"].includes(location.hostname)) return null;
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 3000);
  try {
    const res = await fetch(`${apiBase}/hit`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: location.pathname }),
      signal: ctrl.signal
    });
    if (!res.ok) return null;
    return await res.json();
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}
```

---

## 内容清单（`manifest.path`）接入规范

为防止恶意扫描或已删改旧链接污染冷热门榜，推荐在静态站点构建阶段生成一个清单 JSON 文件并在 `config.toml` 中配置 `manifest.path`。

### 1. JSON Schema 示例

根元素为对象数组，每条记录包含 `permalink` 与 `title`：

```json
[
  {
    "permalink": "/posts/hello-world/",
    "title": "你好，世界"
  },
  {
    "permalink": "/posts/sqlite-wal/",
    "title": "SQLite WAL 模式实践"
  }
]
```

### 2. 路径匹配与热重载机制

- **路径归一化一致**：服务端加载清单时，会自动对每条 `permalink` 调用与 `/hit` 相同的 `NormalizePath` 逻辑（含 URL 解码、去 query/fragment、尾斜杠规范化），并在内存中按归一化后的路径去重。
- **热重载（无需重启服务）**：后台定时器每 `manifest.reload_interval`（默认 `2m`）执行一次 `os.Stat` 检查文件 `mtime` 与大小；发生变化时重新解析并原子替换内存快照，同时立刻清空 `overview` 缓存。若新写入的 JSON 存在语法错误，服务会记录告警日志并继续保留上一份有效快照。
- **常见静态生成器导出方式**：
  - **Hugo**：在 `layouts/index.stats.json` 中输出 `{{ range where .Site.RegularPages "Type" "posts" }}...{{ end }}`；
  - **Astro / VitePress / Hexo**：在构建脚本或自定义插件里将最终生成的文章路由与标题写入 `dist/stats-manifest.json`。
