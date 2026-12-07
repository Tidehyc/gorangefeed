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

---

## 六、R7000 复测（宿舍机，2026-12-07）

同一套压测方法搬到宿舍机重跑，与第四节 laptop 数据严格可比，并追加一轮并发扫描找饱和点。

### 6.1 环境与差异说明

- **机器**：联想拯救者 R7000 2024 款，AMD Ryzen 7 8745H（8 核 16 线程），16GB 内存，Windows，Go `1.27.1`。
- **拓扑不变**：API + MySQL 8.0 + Redis + RabbitMQ + 压测客户端仍同机混部，`info` 级别逐请求 `AccessLog` 不变，演示数据同为 12 条视频 / 6 个账号。
- **与 laptop 的环境差异（需如实标注）**：Prometheus 未启动（SSH 会话内 Docker 拉镜像被凭据助手拦截）；Redis / RabbitMQ 使用本机已有镜像 `redis:7-alpine` / `rabbitmq:3-management` 改标签顶替 compose 的 `7.0-alpine` / `3-management-alpine`，版本线一致；API 监听 `18080`（`8080` 被 Steam 占用）。以上差异对 feed 四个场景的吞吐影响可忽略，但不冒充与 laptop 完全一致的环境。

### 6.2 第一轮：与 laptop 同参数复刻（32 并发、预热 20、每场景 5 秒）

| 压测接口与场景 | 请求总数 | 成功率 | 吞吐 (QPS) | 平均耗时 | P50 | P95 | P99 | laptop QPS / P99 | 倍数 |
|---|---|---|---|---|---|---|---|---|---|
| `GET /api/v1/feed/global?limit=10`（游客 L1 命中） | 13,872 | 100.0% | **2,767.6 req/s** | 11.54ms | 10.78ms | 17.96ms | **21.28ms** | 215.8 / 242.12ms | 12.8× |
| `GET /api/v1/feed/global?limit=10`（登录态动态水化） | 6,014 | 100.0% | **1,199.0 req/s** | 26.63ms | 26.18ms | 32.56ms | **37.11ms** | 139.3 / 335.69ms | 8.6× |
| `GET /api/v1/feed/hot?limit=10`（60 分钟滑动热榜） | 6,333 | 100.0% | **1,262.1 req/s** | 25.31ms | 24.80ms | 31.44ms | **35.50ms** | 86.8 / 793.66ms | 14.5× |
| `GET /api/v1/feed/recommend?limit=10`（多路召回推荐） | 2,785 | 100.0% | **552.1 req/s** | 57.77ms | 56.90ms | 68.22ms | **73.88ms** | 47.3 / 924.27ms | 11.7× |

倍数不全是核数的功劳：8745H 核数翻倍且单核性能显著更强，laptop 4 核同机混部时 API / MySQL / Redis / 压测客户端互相抢 CPU 并大概率撞功耗墙。两组数据口径均为**同机混部**，不代表隔离部署的上限。

### 6.3 第二轮：并发扫描找饱和点（每档 30 秒）

| 场景 | 32 并发 QPS / P99 | 64 并发 QPS / P99 | 128 并发 QPS / P99 | 256 并发 QPS / P99 | 饱和点 |
|---|---|---|---|---|---|
| feed/global 游客 | 3,023.8 / 20.68ms | 3,127.4 / 54.55ms | **3,385.9 / 98.67ms** | 3,374.1 / 212.77ms | ~128 并发，峰值约 3.4k QPS |
| feed/global 登录态 | 1,339.2 / 34.65ms | 1,466.8 / 81.77ms | **1,635.3 / 141.09ms** | 1,625.0 / 328.26ms | ~128 并发，峰值约 1.6k QPS |
| feed/hot 热榜 | 1,541.9 / 29.57ms | **1,922.0 / 55.82ms** | 1,739.1 / 174.20ms | 1,678.9 / 452.11ms | 64 并发到顶，之后越压越慢 |
| feed/recommend 推荐 | 716.0 / 58.14ms | 813.7 / 116.06ms | 897.6 / 205.96ms | **996.4 / 389.62ms** | QPS 未饱和，延迟先爆 |

全程成功率 100.0%。

### 6.4 结论

1. **游客全局流是上限最高的路径**：128 并发下 3,385.9 QPS、P99 98.67ms；登录态因动态水化多轮查询，峰值约为游客的一半。
2. **热榜是唯一随并发上升而吞吐下降的场景**：64 并发峰值 1,922.0 QPS 后回落，256 并发 P99 452.11ms。根因即第五节已点名的每次请求触发 Redis `ZUNIONSTORE` 分钟桶合并，高并发下在 Redis 单线程排队；加 3~5s 短 TTL 结果缓存是明确的下一步优化。
3. **推荐流瓶颈在往返次数**：QPS 随并发持续上升至 996.4，但 P99 同步涨到 389.62ms，多路召回的 DB / Redis 往返是主要成本。
