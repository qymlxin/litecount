# LiteCount 生产部署与运维手册

---

## 1. 交叉编译 Linux `amd64` 二进制

`litecount` 使用纯 Go SQLite 驱动（`modernc.org/sqlite`），无需 CGO。在 macOS 或任意开发机上直接执行：

```bash
make build-linux-amd64
# 等价命令：
# CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/statsd-linux-amd64 ./cmd/statsd
```

验证产物架构：

```bash
file bin/statsd-linux-amd64
# 预期输出包含: ELF 64-bit LSB executable, x86-64
```

---

## 2. 服务器目录结构与 `systemd` 部署

### 推荐目录结构

```text
/opt/litecount/statsd                 # 可执行二进制 (0755, root:root 或 litecount:litecount)
/etc/litecount/config.toml            # TOML 配置文件 (0640, root:litecount)
/var/lib/litecount/stats.db           # SQLite 数据目录 (0750, litecount:litecount)
/var/backups/litecount/               # 定时热备份目录 (0700)
```

### 创建用户与目录

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin litecount
sudo mkdir -p /opt/litecount /etc/litecount /var/lib/litecount /var/backups/litecount
sudo chown -R litecount:litecount /var/lib/litecount /var/backups/litecount
```

### 上传二进制并编写 `/etc/litecount/config.toml`

```bash
sudo install -m 0755 bin/statsd-linux-amd64 /opt/litecount/statsd
```

创建 `/etc/litecount/config.toml`（使用 `openssl rand -hex 32` 生成 `security.stats_salt`）：

```toml
[server]
listen_addr = "127.0.0.1:8088"
api_prefix = "/api/s"

[storage]
db_path = "/var/lib/litecount/stats.db"

[security]
stats_salt = "请替换为_openssl_rand_-hex_32_生成的随机密钥"
allowed_origins = ["https://example.com"]
ip_header = "X-Real-IP"

[guard]
cooldown_duration = "15m"
rate_limit_rps = 3
rate_limit_burst = 10

[cache]
ttl = "30s"

[manifest]
path = "/var/www/example/stats-manifest.json"
reload_interval = "2m"
allowed_path_prefixes = ["/posts/"]
strict = true

[ranking]
hot_limit = 5
cold_limit = 5
max_rank_limit = 50
cold_include_zero = false
```

保护密钥文件权限：

```bash
sudo chown root:litecount /etc/litecount/config.toml
sudo chmod 0640 /etc/litecount/config.toml
```

### 安装并启动 `systemd` 服务

```bash
sudo cp deploy/statsd.service.example /etc/systemd/system/litecount.service
sudo systemctl daemon-reload
sudo systemctl enable --now litecount
```

常用运维命令：

```bash
sudo systemctl status litecount
sudo journalctl -u litecount -f
sudo systemctl restart litecount
```

---

## 3. Nginx 同域反代与真实 IP 验证

参考 [nginx.conf.example](file:///Volumes/xiron/myself/go_projects/litecount/deploy/nginx.conf.example) 将 `location ^~ /api/s/` 加入站点 HTTPS `server {}` 配置中：

```bash
sudo nginx -t && sudo systemctl reload nginx
```

### 验证真实 IP 透传

1. 在站点启用前，使用外网机器或手机蜂窝网络访问站点并发送一次 `POST /api/s/hit`（或检查 Nginx 反代传递的 `$remote_addr`）。
2. 如果网站前面有 **Cloudflare / CDN**，务必在 Nginx 中配置 `ngx_http_realip_module`（`set_real_ip_from` + `real_ip_header CF-Connecting-IP`），否则 `$remote_addr` 全部是 CDN 节点 IP，会导致限流误杀和 UV 严重偏低。
3. 使用浏览器从两个不同公网 IP 访问同一页面，确认 `site_uv` 与 `page_uv` 从 `1` 变为 `2`。

---

## 4. SQLite 热备份、恢复与历史计数修正

### 在线热备份（不中断服务）

安装 `sqlite3` CLI 后使用 [backup.sh](file:///Volumes/xiron/myself/go_projects/litecount/deploy/backup.sh)：

```bash
sudo install -m 0750 deploy/backup.sh /opt/litecount/backup.sh
sudo /opt/litecount/backup.sh
```

配置每日凌晨 03:15 自动备份（`sudo crontab -e`）：

```cron
15 3 * * * DB_PATH=/var/lib/litecount/stats.db BACKUP_DIR=/var/backups/litecount /opt/litecount/backup.sh >/dev/null 2>&1
```

### 数据恢复

```bash
sudo systemctl stop litecount
gzip -dc /var/backups/litecount/stats-20260610-031500.db.gz > /var/lib/litecount/stats.db.restored
sudo mv /var/lib/litecount/stats.db.restored /var/lib/litecount/stats.db
sudo rm -f /var/lib/litecount/stats.db-wal /var/lib/litecount/stats.db-shm
sudo chown litecount:litecount /var/lib/litecount/stats.db
sudo systemctl start litecount
```

### 初始化或手动修正历史计数

若从其他统计系统迁移历史 PV/UV，可在停止服务（或短暂停写）后通过 `sqlite3` 调整基准值（以当前 Unix 秒时间戳为例）：

```sql
-- 修正全站累计 PV / UV
UPDATE site_stats
SET total_pv = 2899, total_uv = 1139, updated_at = strftime('%s', 'now')
WHERE id = 1;

-- 导入单篇文章历史 PV / UV
INSERT INTO page_stats (path, pv, uv, updated_at)
VALUES ('/posts/example/', 91, 48, strftime('%s', 'now'))
ON CONFLICT(path) DO UPDATE SET
  pv = excluded.pv,
  uv = excluded.uv,
  updated_at = excluded.updated_at;
```

---

## 5. 常见排查清单

| 现象 | 可能原因 | 排查与解决 |
| :--- | :--- | :--- |
| `POST /api/s/hit` 返回 `403 origin not allowed` | `security.allowed_origins` 未包含当前站点协议+域名（注意 `www` 与非 `www`、`http` 与 `https` 差异） | 检查浏览器请求头 `Origin` 与 `config.toml` 中 `security.allowed_origins` 是否完全一致 |
| `POST /api/s/hit` 返回 `403 path not allowed` | 开启了 `manifest.strict = true`，但清单尚未包含新发布文章或构建未同步 | 重新生成 `manifest.path` 对应文件，等待 `manifest.reload_interval` 自动热重载 |
| 返回 `429 Too Many Requests` | 单 IP 请求过快，或 Nginx 未透传真实 IP 导致所有用户共享同一代理/CDN IP | 检查 Nginx `X-Real-IP $remote_addr` 及 CDN `real_ip_header` 配置；按需调大 `guard.rate_limit_rps` / `guard.rate_limit_burst` |
| 所有新访客 UV 始终为 `1`（只涨 PV 不涨 UV） | `X-Real-IP` 始终是固定内网/CDN IP，导致所有访客算作同一 IP | 在服务器侧抓包或打印 Nginx `$remote_addr` 与 `X-Real-IP`，修正 CDN Real-IP 模块或 `security.ip_header` |
| `curl` 测试 `POST /hit` 成功但 PV 未增长 | `curl` 默认 `User-Agent` 命中内置 Bot 过滤规则 | 测试时添加 `-H "User-Agent: Mozilla/5.0 ..."` |
| 首页与列表页数字未更新 | `GET /overview` 命中默认 30s 内存缓存 | 正常现象；等待 `cache.ttl` 过期或临时设 `cache.ttl = "0s"` 验证 |
