# GOrangeFeed 测试与端到端压测实测报告

> 本报告记录了在本地完整基础设施栈（Docker Compose：MySQL 8.0 / Redis 7.0 / RabbitMQ 3 / Prometheus）下的**单元测试覆盖率**、**黑盒 E2E 全链路测试**以及 **HTTP 端到端压测**实测结果，用于与 Service 层微基准报告（`docs/BENCHMARK_REPORT.md`）互为补充，统一简历与面试口径。

---

## 一、测试环境

- **运行环境**：Linux x86_64，4 核 CPU，Go `1.27.0`
- **基础设施**：Docker Compose 本地编排
  - MySQL `8.0`（宿主机端口 `3307`，`max_open_conns=100`）
  - Redis `7.0-alpine`（宿主机端口 `6380`，`pool_size=50`）
  - RabbitMQ `3-management-alpine`（宿主机端口 `5673`）
  - Prometheus `v3.1.0`（宿主机端口 `9090`）
- **数据库迁移**：`go run ./cmd/migrate -action up`（Version `15`，`Dirty: false`）
- **演示数据**：`go run ./cmd/seed`（12 条演示视频，6 个账号）

---

## 二、单元测试与真库集成测试（`./internal/...`）

执行命令：
```bash
go test -p 1 -cover ./internal/...
go test -p 1 -coverprofile=/tmp/gorangefeed_cover.out ./internal/...
go tool cover -func=/tmp/gorangefeed_cover.out
```

- **执行结果**：全部分层测试 **100% PASS**，总语句覆盖率 **`71.4%`**。
- **分层覆盖概况**：
  - `internal/domain/...`（12 个包）：多数实体与领域规则覆盖率 **73.5% ~ 100.0%**（`playback` / `upload` 达 `100.0%`，`moderation` `96.5%`，`asset` `95.3%`，`interaction` `94.4%`）。
  - `internal/service/...`（11 个包）：核心业务逻辑覆盖率 **70.6% ~ 98.6%**（`playback` `98.6%`，`feed` `82.9%`，`video` `81.8%`，`notification` `80.2%`，`relation` `78.1%`，`account` `77.9%`，`asset` `77.9%`，`creator` `77.4%`，`moderation` `77.2%`，`upload` `71.8%`，`interaction` `70.6%`）。
  - `internal/http/...`（11 个包）：HTTP 控制器覆盖率 **42.5% ~ 65.7%**。
  - `internal/infra/...`（24 个包）：基础设施与真库持久化覆盖率 **28.6% ~ 88.7%**（`jwt` `90.8%`，`outbox` `88.7%`，`router` `88.7%`，`notification` 持久化 `83.3%`，`upload` 持久化 `83.2%`，`redis` `83.0%`）。

---

## 三、端到端生命周期测试（`./test/e2e/`）

执行命令：
```bash
go test -count=1 ./test/e2e/
```

- **执行结果**：**PASS**（总耗时 **`109.278s`**）
- **覆盖范围**：12 套黑盒 E2E 套件（账号注册登录与 Token 轮转重放拦截、视频上传与 206 Range 播放、分片断点续传、全局/关注/热榜/推荐流、高并发互动与 Outbox 租约回收/死信、分布式 SSE 通知、播放 QoS、创作者中心、收藏与历史、内容合规审核）。

---

## 四、HTTP 端到端压测数据

### 4.1 压测方式
- **被测服务**：`go build -o bin/api ./cmd/api` 后启动本地 `bin/api`（监听 `:8080`，`/readyz` 探针确认 MySQL / Redis / RabbitMQ 就绪）。
- **压测模型**：32 并发 Goroutine 复用 HTTP Keep-Alive 连接（`MaxIdleConnsPerHost=128`），每个场景先预热 20 次请求，再持续压测 **5 秒**。

### 4.2 实测结果

| 压测接口与场景 | 请求总数 | 成功率 | 吞吐 (QPS) | 平均耗时 | P50 | P95 | P99 |
|---|---|---|---|---|---|---|---|
| `GET /api/v1/feed/global?limit=10`（游客 L1 命中） | 1,124 | 100.0% | **215.8 req/s** | 128.19ms | 121.24ms | 210.54ms | **242.12ms** |
| `GET /api/v1/feed/global?limit=10`（登录态动态水化） | 715 | 100.0% | **139.3 req/s** | 226.05ms | 220.99ms | 299.40ms | **335.69ms** |
| `GET /api/v1/feed/hot?limit=10`（60 分钟滑动热榜） | 463 | 100.0% | **86.8 req/s** | 358.81ms | 342.84ms | 549.98ms | **793.66ms** |
| `GET /api/v1/feed/recommend?limit=10`（多路召回推荐） | 253 | 100.0% | **47.3 req/s** | 658.50ms | 632.85ms | 855.23ms | **924.27ms** |

---

## 五、数据对比与工程评价

1. **正确性与稳定性过关**：
   - 全量真库单测 + 12 套 E2E 全部绿灯，32 并发 HTTP 压测下 **0 报错（100% 2xx）**，说明连接池、Singleflight 缓存保护、JWT 鉴权与多级缓存链路在并发下稳定可靠。
2. **Service 微基准与 HTTP 端到端差异的合理性**：
   - `docs/BENCHMARK_REPORT.md` 中的 `1.31~16.59 ms/op` 是 Service 层隔离基准；而 HTTP 端到端在 **4 核同机混部（API + MySQL + Redis + RabbitMQ + Prometheus + 压测客户端）** 且开启 `info` 级别逐请求 `AccessLog` 的条件下，增加了 Gin 路由、软鉴权、JSON 序列化、TCP 往返与 CPU 争抢，因此 32 并发下全局流为 **215.8 QPS（P99 242ms）**。
3. **可继续优化的性能热点**：
   - **热榜与推荐流延迟偏高**：`feed/hot`（86.8 QPS）每次请求触发 Redis 分钟桶 `ZUNIONSTORE` 计算；`feed/recommend`（47.3 QPS）执行多路召回与作者打散，且同机 4 核下 DB/Redis 往返放大了尾延迟。后续可通过热榜短 TTL 结果缓存（如 3~5s）与压测时调高日志级别（`warn`）进一步提升吞吐。
