# cluster 维护者阅读指南

这份导读覆盖 Go Scheduler、Node Manager 和嵌入式 Vue 监视器。Scheduler 支持静态与动态实例、每实例执行容量、每模型有界 FIFO 队列和优雅关闭。

## 1. 当前边界

- 服务调度只把请求交给已配置、已运行的后端，不启动或停止推理进程。
- 配置文件启动时加载，修改后重启。静态后端保持原有流程；可选的 [Manager](../../node-serv/manager/README.md) 通过注册、心跳和全量同步动态增减推理实例。
- 推理请求最多进入一次后端执行尝试，不自动重试，不跟随重定向。
- 后端 URL、内部模型名、后端错误正文、提示词和回答不得进入日志或监视快照。
- 监视器的进程存活/接入状态不是后端健康。后端可用还要求 2xx JSON 响应中的 `status` 严格为 `ok`，端口或任意 2xx 都不能证明 llama.cpp 身份。
- 静态探测最多读取 64 KiB，健康超时覆盖响应头与响应体；健康正文不得进入日志或监视快照。动态节点由 Manager 本地探测并发布可调度实例，Scheduler 按租约撤出离线节点。

当前运行和接口行为以 [Scheduler README](../../cluster-ctl/scheduler/README.md) 为准。历史设计文档描述未来方案时，不能据此给代码写“已实现”的注释。

## 2. 模块地图

| 区域 | 职责 | 建议入口 |
| --- | --- | --- |
| 进程入口 | 参数、配置加载、HTTP Server 超时 | `cmd/scheduler` |
| 配置 | JSON 严格解析、默认值、网络与监视配置校验 | `internal/config` |
| HTTP 接入 | 路由、请求 ID、日志、公开错误 | `internal/cluster/transport` 的 handler |
| 请求与响应 | 严格白名单、可选值三态、后端响应重建与脱敏 | request、response |
| 节点注册与发现 | 登记设备与服务、健康检查、llama.cpp 模型识别、推流观测与公开快照 | `internal/cluster/discovery` 的 registry、device、probe |
| 后端执行 | 超时、取消、单次执行、后端错误分类和大小上限 | `internal/node/runtime` 的 inference |
| 调度状态 | 实例健康、容量与每模型等待队列的单一锁内状态；保留、释放、降级与选择下一个请求彼此原子 | `internal/cluster/scheduler` 的 state 和 health |
| 监视快照与静态托管 | 实例身份、存活/接入、公开模型与后端可用性摘要、Vue 构建产物嵌入 | monitor Go 代码与 `web/dist` |
| 浏览器监视器 | Vue 3 面板、周期/手动刷新、超时中止、过期/失败状态、最后成功快照 | `internal/cluster/transport/web/src` 与公开 Vitest 测试 |

源码位于 [cluster-ctl/scheduler](../../cluster-ctl/scheduler/)。内部包不是稳定的外部 Go SDK；优先通过 HTTP 合同和公开测试理解行为。

## 3. 阅读路径 A：启动与配置

1. 从进程入口确认配置路径和日志初始化。
2. 读配置默认值、未知字段拒绝、监听地址、后端 URL 和模型映射校验。
3. 读 `NewHandler` 的前置条件：配置已经通过加载与验证。
4. 对照 README 的配置表，确认源码注释没有把后端地址或内部模型名暴露到监视器。

## 4. 阅读路径 B：一次推理请求

沿一次 `POST /v1/chat/completions` 阅读：

1. 路由、方法、query 和请求体大小检查。
2. 请求 JSON 白名单；区分字段缺失、显式 `null` 和合法零值。
3. 公开模型别名映射，只把后端模型名发往已配置后端。
4. 健康检查先验证 llama.cpp 的 JSON 就绪身份；配置中的端口和路径只是地址，不能替代该判断。
5. 容量按实例共享：已保留和执行中的请求占用实例槽位，只有未分派的等待者计入每模型队列。选择从该模型的轮询游标开始，跳过不健康或已满的实例。取消与保留在同一锁内裁决，恰好一方获胜。
6. context 超时覆盖连接和响应体读取；客户端取消向 backend 传播。
7. 后端响应大小限制、成功响应重建和公开错误分类。
8. 请求日志中的 `dispatched` 只表示进入一次后端执行尝试，不表示成功，也不证明后端已完成。
9. 聊天的 `X-Trace-ID`、追踪摘要和详情中的 `trace_id`、请求日志三者一致，由随机的 `X-Monitor-Session` 和进程内 `X-Request-ID` 组成；调用方不能指定，重启复用请求 ID 时仍可区分。日志的 `outcome` 与追踪终态一致。保留 `queue_ms`、`execution_ms`，实测微秒字段为 `queue_us`、`execution_us`；早期校验未测量排队时省略 `queue_us`，执行耗时和实例只在 `dispatched` 时记录。

重点思考：连接中断时无法知道后端是否已经执行，因此“再试一次”不是无行为差别的安全操作。

## 5. 阅读路径 C：监视器

先请求只读快照，再读页面状态处理：

```sh
curl http://127.0.0.1:8080/api/v1/monitor/status
```

- `alive` 表示状态 API 能响应；`ready` 表示配置已加载且 HTTP 服务可接受请求。
- 进程可响应时 `alive` 固定为 true；`ready` 在可响应且未开始关闭排空时为 true，排空开始后为 false。进程不响应时，浏览器显示监视中断，而不是收到一个神奇的 `alive:false`。
- Vue 页面、公开模型和后端实例可用性分别渲染；后端不可用不会改写调度器进程的存活/接入含义。
- 页面刷新周期由嵌入 HTML 的当前配置提供，快照中的同名字段用于公开描述，不是动态重配置通道。
- 浏览器用本地最后成功接收时间判断过期；服务端 `observed_at` 用于展示快照时间，避免板卡与浏览器时钟偏差影响新鲜度。
- 防重叠闸门锁保证同一时间只有一轮刷新；超时竞速与 abort 共同防止挂起请求永久阻塞后续刷新。
- 监视失败优先于过期；恢复成功前，不会因为等待更久而把失败覆盖成普通过期。
- 控制器的首次完成 Promise 与快照的 `ready` 布尔值不是同一概念；停止周期定时器也不等于完整中止所有进行中工作。
- Vue 组件与 Vitest 测试位于 `internal/cluster/transport/web/src`，生产构建由 Go 从已提交的 `web/dist` 嵌入；前端变更后必须重新构建并同步产物。

### 节点在线但无法执行推理

先区分静态后端和[动态发现](../../cluster-ctl/scheduler/internal/cluster/discovery/)。静态后端可独立运行。动态节点由 [Manager](../../node-serv/manager/README.md) 负责模型下载与实例生命周期，接口见[节点 API](../api/manager.openapi.yaml)。

依次检查注册与心跳、Scheduler 到 Manager 的回连、模型映射、推理端口健康和空闲容量。节点心跳不能证明推理实例健康。管理接口与推理端口应部署在受信网络。当前成员记录随 Scheduler 重启丢失，移除节点后仍需处理旧加入令牌。详见 [Scheduler 运行说明](../../cluster-ctl/scheduler/README.md)。

## 6. 最小接手路线

从 [Scheduler README](../../cluster-ctl/scheduler/README.md) 准备配置并启动，然后打开根页面。先用状态 API 确认实例与公开模型，再运行一个公开成功测试观察别名映射和响应脱敏：

```sh
cd cluster-ctl/scheduler
go test ./internal/cluster/transport -run '^TestChatCompletionMapsAliasAndSanitizesResponseAndLogs$'
go test ./internal/cluster/transport -run '^TestMonitorStatus$'
```

这些测试使用本地测试后端，不需要真实模型。真实后端和 RK3566 板端联调是后续独立验证，不得从测试成功推断板端网络已经畅通。

## 7. 验证入口

从仓库根运行以下命令。

```sh
go test -count=1 ./cluster-ctl/scheduler/... ./node-serv/manager/...
go vet ./cluster-ctl/scheduler/... ./node-serv/manager/...
go build ./cluster-ctl/scheduler/... ./node-serv/manager/...
```

前端检查从仓库根开始，修改 Vue 或 [集群 API](../api/cluster.openapi.yaml) 后同步嵌入资源。

```sh
cd cluster-ctl/scheduler/internal/cluster/transport/web
npm ci
npm run typecheck
npm test
npm run build
cd ../../..
go test ./...
go vet ./...
go build ./cmd/scheduler
GOOS=linux GOARCH=arm64 go build -o scheduler-linux-arm64 ./cmd/scheduler
```

环境具备 CGO 和 C 编译器时再运行 `go test -race ./...`；否则记录环境限制。Vitest 与 jsdom 验证公开监视控制器和 Vue 用户可观察行为，不是真实浏览器 E2E。修改 HTTP 或监视语义时，必须同步 README、示例配置和公开测试。

## 8. 修改注释时的检查

- Go 导出符号使用官方 Go doc，私有符号只解释非显然契约。
- TypeScript 监视控制器导出边界说明注入、状态和生命周期；Vue 模板使用安全文本插值。
- 注释解释超时、取消、不重试、脱敏和时钟选择的原因，不逐行复述代码。
- 发现当前行为与文档不一致时先确认事实；需要改变行为的修复另立提交。

## 9. 后续学习目录

需要修改对应逻辑时再深入，不要求一次读完。每个条目都要回到当前公开测试验证理解。

| 学习主题 | 与 cluster 的关系及待回答问题 | 精选资料 |
| --- | --- | --- |
| Go context | 取消和截止时间怎样跨请求传播，为什么 CancelFunc 不等待工作真正结束？ | Go 官方 [Context 教程](https://go.dev/blog/context) 与 [context 包](https://pkg.go.dev/context) |
| HTTP 幂等与重试 | 请求已执行但响应丢失时，为什么盲目重试会改变效果，请求标识能解决什么？ | [RFC 9110 §9.2.2](https://www.rfc-editor.org/rfc/rfc9110.html#section-9.2.2) 与 AWS Builders’ Library 的 [Making retries safe with idempotent APIs](https://aws.amazon.com/builders-library/making-retries-safe-with-idempotent-APIs/) |
| 墙上与单调时间 | 为什么服务端观测时间适合展示，而浏览器新鲜度判断需要自己的接收时间？ | [Go time 包](https://pkg.go.dev/time) 中 monotonic clock 的说明 |
| JSON 缺失、`null` 与零值 | 为什么普通指针不足以区分所有输入状态，合法零值如何保留？ | [Go encoding/json](https://pkg.go.dev/encoding/json) 的 unmarshalling 规则 |
| 浏览器超时与取消 | 为什么 Promise 竞速不等于取消，AbortSignal 如何真正传给 fetch？ | MDN [Promise.race](https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/Promise/race) 与 [AbortController](https://developer.mozilla.org/en-US/docs/Web/API/AbortController) |
| 状态机建模 | 如何把健康、过期、失败和恢复写成明确优先级，而不是相互覆盖的布尔值？ | David Harel 的 [Statecharts 原始论文](https://doi.org/10.1016/0167-6423(87)90035-9) |
