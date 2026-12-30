# GOrangeFeed 微基准测试报告（口径修订版）

> [!WARNING]
> **口径修订说明（2026-12-30）**：本报告记录的是 **`test/benchmark/` 下的 Service / Repo 层隔离微基准**（非 HTTP 全链路、非生产级 NFR 达标证明）。经 2026-12-27 深审核查，原报告存在将 `b.RunParallel` 的 `ns/op` 当作 P99、规模/并发度/桶数与代码不符、热榜命中快照缓存、引用不存在的 Playback benchmark 等失实表述，现已按代码事实修正，**未编造任何新实测数字**，需要重新建立分位数压测基线的项目均标注「**待重测**」。

---

## 一、压测范围与代码核查前提

1. **跳过 HTTP 链路**：`test/benchmark/benchmark_helper_test.go` 虽装配了 `gin.Engine`，但 6 个 benchmark **均未发起 HTTP 请求**，而是直调 Service / Repo，跳过了 TCP、Gin 路由、JSON 序列化、JWT 鉴权、AccessLog 与限流中间件。
2. **依赖装配差异**：`benchmark_helper_test.go` 构造 `FeedSvc` 时**遗漏**了生产 `cmd/api/main.go` 挂载的 Tag 与 Favorite 水化依赖，因此读路径工作量低于生产真实链路。
3. **无分位数统计**：全部 6 个基准均使用 Go 原生 `b.RunParallel`，全套件**零 P50/P95/P99 分位数统计代码**。

---

## 二、测试环境配置（历史记录）

> **环境版本与部署加注**：下表为原报告当时的记录（**早于后续重构**），其中 `Go 1.23.8 / Redis 7.2 / RabbitMQ 3.12` 与当前仓库 `go.mod`（`go 1.26.0`）及 `docker-compose.yml`（`redis:7.0-alpine`、`rabbitmq:3-management-alpine`）不符；且所有容器与压测进程均为**同机混部**。

| 软硬件维度 | 原报告记录参数 | 当前仓库核对备注 |
|---|---|---|
| **操作系统** | Linux 6.6.137+ / x86_64 | 同机混部 |
| **CPU 处理器** | Intel(R) Core(TM) i5-8200Y CPU @ 1.30GHz (4 虚拟核心) | `b.RunParallel` 未设 `SetParallelism`，实际默认并发 = **4** |
| **系统内存** | 16 GB RAM | — |
| **Go 运行环境** | 原报告写 Go 1.23.8 linux/amd64 | 当前 `go.mod` 为 `go 1.26.0` |
| **MySQL 拓扑** | Docker 部署 MySQL 8.0 (端口 3307), InnoDB, 垂直分表 (`video_stats`) | 同机混部 |
| **Redis 拓扑** | 原报告写 Redis 7.2 (端口 6380), 单机 Standalone | 当前 `docker-compose.yml` 为 `redis:7.0-alpine` |
| **RabbitMQ 拓扑** | 原报告写 RabbitMQ 3.12 (端口 5673) | 当前 `docker-compose.yml` 为 `rabbitmq:3-management-alpine`（基准未实际发 MQ） |

---

## 三、基准测试场景与历史数据（修正口径）

执行命令：
```bash
go test -v -bench=. -benchmem -run=^$ ./test/benchmark/...
```

> **如何正确解读 `ns/op`**：Go `testing.B` 在 `b.RunParallel` 模式下输出的 `ns/op = 总墙钟时间 / 总操作数`，即 **`1 / QPS`（吞吐倒数）**。在 4 核机器默认 4 并发下，`ns/op` 大约等于单请求平均延迟的 **1/4**，既**不是**单请求平均延迟，更**不是 P99**。

### 3.1 历史 `test/benchmark/` 原始输出与实际测试条件核对

| 测试用例名称 | 实际代码条件（非原报告宣传口径） | 历史 `ns/op`（= 1/QPS） | 折算 `ms/op`（非延迟/非 P99） | 单次内存分配 (B/op) | 堆分配次数 (allocs/op) | 判定状态 |
|---|---|---|---|---|---|---|
| `BenchmarkFeed_GlobalLatest_L1Hit_Parallel` | 单作者 **50 条视频**（非 10,000）；默认 **4 并发**（非 1,000）；直调 Service 命中 L1；缺 Tag/Favorite 水化 | 1,308,329 ns/op | 1.31 ms/op | 18,183 B/op | 199 allocs | **待重测**（原误判 P99 < 10ms PASS） |
| `BenchmarkFeed_GlobalLatest_Hydrated_Parallel` | 单作者 **50 条视频**；默认 **4 并发**；直调 Service；缺 Tag/Favorite 水化 | 3,608,805 ns/op | 3.61 ms/op | 36,512 B/op | 387 allocs | **待重测**（原误判 P99 < 30ms PASS） |
| `BenchmarkFeed_HotWindow_Aggregation_Parallel` | **30 个分钟桶**（非 60）、**50 条视频**；默认 **4 并发**；`MergeWindow` 2 分钟快照缓存命中率约 99.9%，几乎未执行 `ZUNIONSTORE` | 2,608,414 ns/op | 2.61 ms/op | 19,242 B/op | 243 allocs | **待重测**（原误判 P99 < 50ms PASS） |
| `BenchmarkFeed_Recommend_MultiSourceRecall_Parallel` | **50 条视频**；默认 **4 并发**；直调 Service；缺 Tag/Favorite 水化 | 16,594,007 ns/op | 16.59 ms/op | 236,303 B/op | 3,422 allocs | **待重测**（原误判 P99 < 80ms PASS） |
| `BenchmarkInteraction_ConcurrentLikes_SameVideo_Parallel` | 默认 **4 并发**（非 300）；仅调 `LikeVideo`（从未调 `UnlikeVideo`，非交替赞/取消） | 13,680,756 ns/op | 13.68 ms/op | 24,174 B/op | 298 allocs | **待重测**（原误判 P99 < 120ms PASS） |
| `BenchmarkOutbox_ClaimLease_And_Dispatch_Parallel` | 仅预置 **2,000 条**（100 批）、复用同 `workerToken`、`benchtime=1s` 下 `b.N` 仅约 4~5 次，样本极小且长跑会耗尽空转；**未实际发 RabbitMQ** | 253,127,582 ns/op | 253.13 ms/op（Batch 20） | 220,196 B/op | 2,654 allocs | **待重测**（样本极小，仅参考） |

---

## 四、各链路架构说明与口径修正

### 4.1 全局流多级缓存与动态水化（L1~L4）
- **历史数据说明**：`1.31 ms/op`（游客 L1 命中）和 `3.61 ms/op`（登录态水化）均为 4 并发 Service 层吞吐倒数（对应单作者 50 条视频、缺少 Tag/Favorite 水化），**不能作为生产级 P99 指标引用**。
- **架构机制事实**：L1 确实只存公共纯 ID 骨架，游客与登录用户共享 Key 并由 Singleflight 防击穿；动态水化通过 L3/L4 批量获取及 `BatchIsLiked`/`BatchIsFollowed` 装配。

### 4.2 滑动窗口热榜分钟桶与快照翻页
- **口径修正**：原报告称「对最近 60 个分钟桶执行 `ZUNIONSTORE` 聚合排序耗时 2.61 ms」与代码不符：
  1. `feed_benchmark_test.go` 仅灌入 **30 个分钟桶**、50 条视频；
  2. `hot_store.go` 的 `MergeWindow` 已有 2 分钟快照缓存，除首次外约 99.9% 的迭代**未执行 `ZUNIONSTORE`**；
  3. `2.61 ms/op` 为 4 并发 `1/QPS`，并非单次聚合延迟。
- 真实冷启动聚合与高并发快照读取成本**待重测**。

### 4.3 推荐流召回、去重与作者打散
- **口径修正**：`16.59 ms/op` 为 50 条视频、4 并发、直调 Service（无 HTTP/无 Tag/无 Favorite）下的 `1/QPS`，不代表 10,000 视频或 80ms P99 SLO 达标，**待重测**。

### 4.4 热点视频并发点赞与行锁拆分
- **口径修正**：`test/benchmark/interaction_benchmark_test.go` 未设 `b.SetParallelism`，在 4 核上实际仅 **4 并发**（非 `300 并发`），且循环内仅调用 `LikeVideo`（未调用 `UnlikeVideo`）。`13.68 ms/op` 为 `1/QPS`，不是单次 P99，**待重测**。

### 4.5 播放 QoS 配置与指标上报
- **口径修正（无代码证据）**：原报告声称「单次批量上报接口时延均在 1~3 ms 内完成」。经核查，`test/benchmark/` 中**不存在任何 Playback Benchmark**，该数字无代码与实测证据，现已删除，**待补充基准测试**。
- **已核实实现**：`GET /api/v1/playback/config` 按网络类型下发预加载与缓冲配置（WiFi 预加载 3 条/300ms；4G 1 条/400ms；弱网 0 条/800ms）；`POST /api/v1/playback/events` 累加 Prometheus 指标（本轮已补批量上限 100 条、请求体 1 MiB 与字段值上限校验）。

---

## 五、结论与重测前提

本套件证明了上述 6 条核心 Service / Repo 路径在本地小规模数据（50 视频 / 4 并发 / 同机混部）下可正常跑通，但**尚不足以证明生产级 NFR（如 10,000 视频、1,000 并发 P99 < 80ms 或单视频 300 并发 P99 < 120ms）已达标**。

若需产出可用于生产验收或对外承诺的性能基线，需满足以下重测前提：
1. 压测端与被测 API / MySQL / Redis / RabbitMQ **分机隔离部署**；
2. 走完整 **HTTP 链路**（含 Gin、鉴权、Tag/Favorite 水化、限流与日志），并将可复现压测脚本纳入仓库；
3. 使用真实 **P50/P95/P99 分位数统计**（如 hdrhistogram 或独立压测工具），严禁将 `testing.B` 并行 `ns/op` 当作延迟；
4. 明确数据规模（冷区 vs 热区分布、`publish_seq` 连续填充）、缓存预热与命中率、以及读写混合比例；
5. 补齐 `Playback` 基准测试与真实发 RabbitMQ 的 Outbox 压测。
