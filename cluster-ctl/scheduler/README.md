# Inference scheduler: bounded queues, capacity and health

A standard-library Go HTTP service that forwards nonstreaming text chat requests to **already-running** OpenAI-compatible backends. It does not start or stop inference processes. Each request is dispatched to a configured healthy instance mapped to the requested model: instances carry their own execution capacity shared by every model mapped to them, and each public model has a bounded FIFO queue with a wait timeout, with reservations rotating across the model's healthy instances in round-robin order.

## Repository workspace

Open the repository root in VS Code. The root [Go workspace](../../go.work) includes Scheduler and [Node Manager](../../node-serv/manager/README.md). Static backends remain supported; for a cluster without static backends, see the [managed-only configuration](../../node-serv/manager/configs/scheduler.json). Manager owns model downloads and processes; Scheduler exposes the [management API](../../docs/api/cluster.openapi.yaml) and routes inference directly. Run these checks from the repository root:

```sh
go test -count=1 ./cluster-ctl/scheduler/...
go vet ./cluster-ctl/scheduler/...
go build ./cluster-ctl/scheduler/...
```

Target development pull requests at `main`. Reserve `release` for publishing approved versions.

## 双节点回归测试

在仓库根目录运行以下命令。默认测试使用回环 HTTP 后端和模拟 llama-server 的测试子进程，无需模型、远端机器或管理凭据。

```powershell
go test -count=1 ./cluster-ctl/scheduler/... ./node-serv/manager/...
```

动态节点测试通过管理接口注册两个单槽实例，验证聊天轮询、六个并发请求中四个等待、故障切换与恢复。排空测试让两个请求逆序结束，检查最后一个请求释放后监视快照不再包含失效实例。Manager 测试通过任务接口检查模型损坏提示及日志脱敏。

### 实机前置条件

准备两台已授权且空闲的 Windows 测试机。每台机器运行一个 [Manager](../../node-serv/manager/README.md)，并向同一台仅动态注册的 Scheduler 发布一个运行中的 `chat` 实例。两个实例必须可调度，启动配置的 `parallel` 必须为 1。Monitor 应恰好显示两个不同 Manager 的单槽 `chat` 路由，测试期间不要发送其他请求。

动态模型需要至少四个等待槽。默认 `queue_capacity` 为 16，默认 `queue_timeout` 为 15 秒。并发测试使用 32 个输出 token，避免排队请求因测试负载本身超时。硬件过慢或模型启动过慢仍会使测试失败，这不构成通过证据。

实机测试只连接 `DIST_INFER_PAIR_URL` 指定的 Scheduler。测试不部署服务，不使用 SSH，不修改防火墙。生命周期测试还需要 Scheduler 管理员令牌，通过现有 `/api/v1/nodes/{node}/instances/{instance}` 代理调用 Manager API。

### 环境变量和副作用

| 环境变量 | 用途 |
| --- | --- |
| `DIST_INFER_PAIR_URL` | Scheduler 根地址。设置后启用 smoke 和并发测试 |
| `DIST_INFER_ADMIN_TOKEN` | Scheduler 管理员令牌，仅生命周期测试读取 |
| `DIST_INFER_LIVE_LIFECYCLE` | 必须显式设为 `1` 才启用生命周期测试 |

三个实机测试默认跳过。设置 `DIST_INFER_PAIR_URL` 后运行整个 transport 包会执行其中两个测试。生命周期测试只在三个变量同时满足条件时执行。

| 测试 | 推理请求 | 副作用和通过条件 |
| --- | --- | --- |
| `TestLiveManagedPair` | 六次串行请求，每次 `max_tokens=32` | 不修改实例。每个 Manager 必须恰好完成三次，响应必须非空并带 `X-Request-ID`，Monitor 必须有对应 `completed` 事件 |
| `TestLiveManagedPairConcurrent` | 六次并发请求，每次 `max_tokens=32` | 不修改实例。Monitor 必须实际显示两个执行中作业、每实例最多一个作业和 `waiting[chat]=4`，最后六个请求全部成功。推理过快而未观察到该状态时明确失败为未验证 |
| `TestLiveManagedLifecycle` | 共六次，其中长请求使用 `max_tokens=256`，其余使用 32 | 对两个实例执行 `restart?force=true`，依次执行不带 `force` 的 `stop`，最后执行 `start`。测试造成暂时不可用，检查 503 `model_unavailable`、404 `model_not_found`、执行中停止、租约后清理和恢复。长请求可能成功，也可能因停止返回 502 `backend_unavailable` |

表中的请求数不包括 Monitor、实例和任务轮询。测试日志只包含聚合状态、请求 ID 和实例 ID，不记录令牌、地址或响应正文。

### 独立运行 smoke

```powershell
$env:DIST_INFER_PAIR_URL = 'http://127.0.0.1:8080'
try {
    go test -count=1 -v ./cluster-ctl/scheduler/internal/cluster/transport -run '^TestLiveManagedPair$'
} finally {
    Remove-Item Env:DIST_INFER_PAIR_URL
}
```

### 独立运行并发队列

```powershell
$env:DIST_INFER_PAIR_URL = 'http://127.0.0.1:8080'
try {
    go test -count=1 -v ./cluster-ctl/scheduler/internal/cluster/transport -run '^TestLiveManagedPairConcurrent$'
} finally {
    Remove-Item Env:DIST_INFER_PAIR_URL
}
```

### 独立运行实例生命周期

```powershell
$env:DIST_INFER_PAIR_URL = 'http://127.0.0.1:8080'
$env:DIST_INFER_ADMIN_TOKEN = '替换为 Scheduler 管理员令牌'
$env:DIST_INFER_LIVE_LIFECYCLE = '1'
try {
    go test -count=1 -v -timeout=15m ./cluster-ctl/scheduler/internal/cluster/transport -run '^TestLiveManagedLifecycle$'
} finally {
    Remove-Item Env:DIST_INFER_PAIR_URL
    Remove-Item Env:DIST_INFER_ADMIN_TOKEN
    Remove-Item Env:DIST_INFER_LIVE_LIFECYCLE
}
```

生命周期测试的失败清理会尝试启动未运行的两个实例，并等待它们达到 `desired=true`、`status=running`。强制终止测试、断网或机器关机可能绕过清理。执行者必须检查两个 Manager 和 Monitor；如有实例未运行，通过现有 Scheduler 代理分别调用 `start`，确认两个实例恢复运行且聊天路由可用。不要把令牌或含凭据的地址写入日志。

## Run locally

[Windows 笔记本部署与完整推理验证](../spike/README.md)涵盖模型下载、校验、启动、心跳检查和请求日志核对。

Go 1.22 or newer is required; there are no third-party module dependencies.

```sh
cd cluster-ctl/scheduler
go test ./...
go run ./cmd/scheduler -config ./config.example.json
```

With the workspace's portable Windows toolchain, replace `go` with the absolute executable, for example:

```powershell
$go = "D:\workspace\exp-AIoT-rk3566\.cache\go1.27.4\go\bin\go.exe"
& $go test ./...
& $go run ./cmd/scheduler -config ./config.example.json
```

Open `http://127.0.0.1:8080/` for the embedded Vue 3 monitor. The built frontend is committed and embedded in the Go binary, so normal Go tests and runs need no separate frontend server or package installation.

Edit a copy of `config.example.json` so `backends[].url` points to the running backend's full chat-completions endpoint. Set each `backend_model` to the model name or alias expected by that backend. The scheduler sends this value only to the backend; it never returns or logs it.

The example's `127.0.0.1:8081` is configuration input, not service discovery or a reserved scheduler port. Confirm that the selected address is free and make the inference launch arguments and scheduler URL match. `cluster-ctl/spike/start-inference.ps1` therefore requires explicit `-ListenAddress` and `-Port` values instead of silently choosing another endpoint.

```sh
curl http://127.0.0.1:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen3.5-0.8b-q8","messages":[{"role":"user","content":"Say hello."}],"max_tokens":64,"temperature":0.2}'
```

## Package layout

- [节点注册与发现](internal/cluster/discovery/) 负责启动时登记设备与服务、定期检查实例、识别 llama.cpp 模型并读取推流状态。
- [Cluster scheduler](internal/cluster/scheduler/) owns admission, queues, capacity, and availability.
- [Cluster transport](internal/cluster/transport/) owns the public HTTP API and embedded monitor.
- [Node runtime](internal/node/runtime/) calls already-running inference instances.
- [Node agent](internal/node/agent/) documents the future machine-level boundary; no agent process is required.

### 节点注册与发现

进程入口用同一份已校验配置创建调度状态和 `discovery.Registry`。注册表在启动时建立设备、实例与公开模型的关联。没有设备列表时，每个推理实例独立登记。新增设备或修改连接关系需要更新配置并重启。当前没有远程自注册接口，也不扫描局域网。

`Registry.Run` 为每个推理实例和推流状态源独立轮询。调度器实现 `discovery.Observer`，在网络请求前记录健康版本，完成后在调度锁内更新可用性与模型映射，防止过期结果撤销执行失败引起的降级。推流状态独立更新，不影响推理分配。监视器合并 `Registry.Snapshot()` 和调度状态，读取快照不会发起网络探测。退出时主进程取消轮询并等待探测结束。

独立验证可在调度器目录运行 `go test -count=1 ./internal/cluster/discovery`。

## Static configuration

Configuration is loaded and fully validated once at startup. Restart to change it. Unknown fields, malformed durations, invalid URLs or health paths, missing values, duplicate IDs, unsafe instance IDs, unknown instance references, and nonpositive limits prevent startup. Two backend forms are accepted; mixing them in one file — at the top level or per model — is an error.

### Canonical form

| Field | Required | Default / rule |
| --- | --- | --- |
| `listen_address` | No | `127.0.0.1:8080`; `host:port`, numeric port 1–65535 |
| `max_request_body_bytes` | No | `1048576` (1 MiB); allowed range 1–16777216 (16 MiB) |
| `execution_timeout` | No | `"120s"`; positive Go duration string |
| `health_check_interval` | No | `"1s"`; positive Go duration string |
| `health_check_timeout` | No | `"1s"`; positive Go duration string |
| `shutdown_timeout` | No | `"15s"`; positive Go duration string. Bounds graceful process drain: queued waiters are woken immediately, in-flight requests get up to this long to finish before a hard stop cancels them |
| `monitor.instance_id` | No | `"default"`; nonempty stable instance identity without surrounding whitespace |
| `monitor.heartbeat_expiry` | No | `"35s"` (minimum `"1s"`). Withdraw managed routes at this age. |
| `monitor.heartbeat_offline` | No | `"90s"`. Must exceed the expiry threshold. |
| `monitor.refresh_interval` | No | `"5s"`; positive Go duration string |
| `backends` | Yes | At least one static instance |
| `backends[].id` | Yes | Unique public safe label: ASCII letters, digits, dots, underscores, and hyphens, with at least one letter or digit. IDs appear in monitor status and request logs |
| `backends[].url` | Yes | Absolute `http` or `https` chat-completions URL with a nonempty host. Numeric ports must be 1–65535. An omitted port uses the scheme default. Userinfo, queries, and fragments are disallowed |
| `backends[].health_path` | No | `"/health"`; root-relative URI path on the same origin with a single leading `/`. Queries, fragments, backslashes (raw or percent-encoded), scheme-relative or absolute URLs, invalid percent escapes, empty strings, and explicit `null` are rejected. Valid percent-encoded segments are sent exactly once |
| `backends[].max_concurrency` | No | `1`; positive integer. The number of executions this instance may run at once, **shared by every model mapped to it**. One ID is one already-running execution endpoint: two `backends[]` entries with the exact same chat URL are rejected, so a copied endpoint cannot claim a second independent capacity allocation; map additional models to the same instance instead |
| `backends[].discover_llama` | No | Enables single-model discovery under the instance ID |
| `monitor.devices` | No | Physical devices and their connections, described below |
| `models` | Conditional | At least one manual or automatically generated mapping is required. Public IDs must be unique |
| `models[].id` | Yes | Nonempty cluster model ID without surrounding whitespace |
| `models[].backends` | Yes | At least one mapping; each instance may appear at most once per model. The configured order is the selection order |
| `models[].backends[].instance_id` | Yes | A configured `backends[].id` |
| `models[].backends[].backend_model` | Yes | Nonblank backend model name; may be a local backend path |
| `models[].queue_capacity` | No | `16`; positive integer. How many requests of this model may wait for capacity at once |
| `models[].queue_timeout` | No | `"15s"`; positive Go duration string. How long one accepted request may wait for capacity before it fails with 503 `queue_timeout` |

### Legacy form

The legacy single-backend form stays accepted and normalizes to one static instance with the public ID `default`:

```json
{
  "backend": {
    "url": "http://127.0.0.1:8081/v1/chat/completions",
    "health_path": "/health"
  },
  "models": [
    {"id": "qwen3.5-0.8b-q8", "backend_model": "qwen3.5-0.8b-q8"}
  ]
}
```

`backend.health_path` is optional and follows the same rules and default as `backends[].health_path`. The legacy `backend` object also accepts an optional `max_concurrency` with the same per-instance meaning and a default of 1. Each `models[].backend_model` maps the public model to the `default` instance. Both forms normalize into the same runtime instance/model mapping, so behavior below is identical for either input.

The example binds only to loopback and configures one backend. Add one `backends[]` entry with its own `url` for every additional running endpoint and reference each entry's `id` from the models that should use it. For example, a second llama.cpp on port 8082 becomes `{"id": "local-llm-b", "url": "http://127.0.0.1:8082/v1/chat/completions"}` in `backends[]`, and a model that should use it gains a mapping `{"instance_id": "local-llm-b", "backend_model": "..."}` in its `models[].backends` list. A field-network address such as `192.168.50.2:8080` must be configured explicitly. This slice has no authentication, TLS, or source allowlist; do not expose it to untrusted networks. Configuring an address does not change firewall or network settings.

The HTTP server also uses 5-second read-header, 15-second request-read, and 60-second idle timeouts. By default its write deadline is the longest configured `queue_timeout` plus the execution timeout plus 15 seconds of slack; validation rejects configurations whose values would overflow that sum. Successful backend responses are limited to 4 MiB.

## Inference instances and health

Every configured instance owns one health state, shared by all models that map to it, and every instance starts **unavailable**. The scheduler probes each instance with a bounded `GET` to its health URL (the instance origin plus its health path). A ready llama.cpp instance must return a 2xx `application/json` response whose JSON `status` field is exactly `ok`; charset parameters and additional JSON fields are accepted. HTML, empty responses, malformed JSON, missing or non-`ok` status, and non-JSON media types do not prove inference readiness, so an unrelated HTTP server cannot become available merely by returning 2xx. Redirects are not followed.

Health response bodies are limited to 64 KiB and are never copied into monitor snapshots or logs. The first check runs as soon as the process starts and repeats every `health_check_interval`; each probe is bounded by `health_check_timeout` across both response headers and body reading, so a stalled payload times out and is unavailable. At most one probe per instance runs at a time, and a slow instance never delays probes of other instances or HTTP requests.

A chat request takes capacity on a configured healthy instance mapped to the requested model, using that mapping's `backend_model`. Selection starts at the model's round-robin cursor and advances past each unhealthy or full instance to the next eligible mapping. When every mapped instance is unhealthy or full, the request waits in its model's FIFO queue and is awakened by a capacity release or a health recovery without any client retry. An unknown public model remains 404 `model_not_found`.

## Queues, capacity and dispatch

Limits are set at two different levels, and the distinction matters:

- **Per instance** (`backends[].max_concurrency`): how many requests may execute on that backend at once, shared by all models mapped to it. Reserved and in-flight executions consume the instance slot until the backend execution completes, which happens before the client response finishes writing.
- **Per public model** (`models[].queue_capacity`, `models[].queue_timeout`): how many requests of that model may wait unassigned, and for how long. Queues are FIFO in arrival order; a request may skip the queue and take capacity immediately only when no earlier request of the same model is still waiting.

Selection for a queued (or immediate) reservation starts at a per-model round-robin cursor over the model's configured mappings and skips unhealthy or full instances, so consecutive requests spread across eligible instances and a busy instance never blocks a model that also maps to a free one. Cancellation and expiration remove a waiter promptly under the dispatch lock: assign-versus-cancel has exactly one winner, an assigned-but-canceled request releases its slot without calling the backend, and a dead waiter never blocks the queue. Health demotion and capacity release are atomic relative to selecting the next request, so a just-demoted instance is never picked by the dispatch that follows.

A connection failure, an execution timeout (including a stalled response body), or an incomplete transport-level read suspends the dispatched instance: it receives no further requests until a health check started after the failure succeeds. A probe that began before the failure is stale and cannot mark the instance healthy. Backend HTTP 4xx/5xx responses, chat redirects, and caller cancellation or deadlines leave availability unchanged; a caller-imposed deadline still produces the established 504 `backend_timeout` response. Health polling runs only under the process lifecycle: it starts with the server and is canceled and awaited when the server stops.

## Browser monitor

The scheduler serves the Vue 3 + TypeScript browser page at `GET /`, its built assets below `GET /assets/`, and a read-only snapshot at `GET /api/v1/monitor/status`. Monitor endpoints reject query parameters and methods other than GET. Unknown routes retain the JSON 404 contract; there is no SPA fallback.

The snapshot contains the configured instance ID, `alive`, `ready`, `observed_at`, `refresh_interval_ms`, a configuration summary containing only public model IDs and their count, and `backend_instances`: one entry per configured inference instance with its public `instance_id`, current `available` flag and execution and probe details, in configured order. `alive` means the status API responded; `ready` means configuration loaded, the HTTP service accepts requests, and shutdown drain has not begun — once drain starts, `ready` is false while the process can still respond. Neither value asserts inference-backend or model health; per-instance `available` reflects the health gate at observation time. Backend URLs, health paths, and backend model names are not exposed.

Each instance's `metrics` is maintained by Scheduler in constant space. Execution duration starts immediately around the actual dispatch callback, excluding queueing, debug holds, and the client write. `running` comes from current jobs. `succeeded`, `failed`, and `canceled` are exclusive completed-execution counters; `timeouts` and `unavailable` are subsets of `failed`, not additional outcomes. Probes, demotion itself, queue denials, and cancellation before execution do not increment completion counters. `average_us` and `last_us` include every completed execution, including failure and cancellation. They and `updated_at` are absent before the first completion, while a measured zero is emitted as `0`. `updated_at` is the UTC completion time. `stale` uses Scheduler's monotonic clock and becomes true at least 60 seconds after the last completion: it labels an old sample, not backend health, and is independent of Manager heartbeats. Metrics survive same-instance service syncs and reset when an instance is removed or replaced; restart also clears them. The browser shows these values per service, distinguishes missing or empty samples from zero, and accepts snapshots from older Schedulers without `metrics`.

### 集群监视器

在 `cluster-ctl/scheduler` 目录运行 `go run ./cmd/scheduler -config ./config.topology.json`，打开 http://127.0.0.1:18080/ 。

[双节点示例](config.topology.json)使用本机 8081 和[开发板的 SSH 转发端口 18081](../../node-serv/AIoT-rk3566/inference/README.md)。服务未启动时卡片仍显示，识别成功后启用对话。原有[手动配置](config.example.json)继续可用。

- 在 `monitor.devices` 中按父节点优先的顺序填写公开的 `id`、显示名 `label`、设备类型 `kind`（pc、board、server）、可选标签 `tags` 和实例 ID 列表 `instances`。每个实例必须恰好归属一台设备。只有推流服务的设备可以留空实例列表。用 `parent` 和 `link` 指明上游设备和连接名称。连线展示配置关系，不代表实时网络质量。省略设备列表时，每个实例独立显示。
- 推流服务可提供只读 HTTP 状态地址 `stream_status_url`，返回 application/json 格式的 `{"streaming":true}` 或 `{"streaming":false}`。调度器按健康检查周期独立读取，不跟随重定向。快照中的 `streams` 按设备 ID 记录结果。失败或缺值表示未知，未配置时显示未接入。状态地址不会出现在页面。
- 自动模式只访问事先配置的服务地址。每次健康检查成功后，按 [llama.cpp 服务接口](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md)读取同源根路径 `/props` 和 `/v1/models`。要求正数 total_slots、default_generation_settings.n_ctx 和唯一非空模型 ID。识别依据是接口特征，不能证明服务身份。自动实例以实例 ID 作为公开模型别名，实际模型名只在内存中使用。识别失败时停止分配，下次检查自动重试。多模型服务使用手动映射，同一实例不可混用两种模式。
- 快照中的 `devices[].services` 包含实例 ID、公开模型列表和自动识别开关。对话通过 `POST /v1/chat/completions` 携带 `X-Backend-Instance` 固定目标。模型不匹配返回 404，目标不可用、满载或已有排队请求时立即返回 503，不转发到其他实例。省略请求头沿用原有排队和轮询。页面以非流式方式发送完整对话历史，超出模型上下文时可新建对话。关闭窗口或切换模型会清空历史。

选择节点可查看执行中的请求、并发上限、最近心跳和异常排查建议。下方日志、作业与异常页签共用独立的节点筛选器。手动刷新只读取快照，不触发额外探测。调度器继续按原有健康检查规则暂停和恢复分配。

| 快照字段 | 含义 |
| --- | --- |
| `probe_interval_ms` | 调度器配置的探测周期，单位毫秒 |
| `backend_instances[].capacity`、`jobs` | 并发上限和执行尝试列表。每项含进程内请求 ID、公开模型名、UTC 开始时间。短作业结束后可在请求追踪中查看 |
| `backend_instances[].metrics` | Scheduler 汇总的执行中、成功、失败、取消、超时、不可用计数及平均/最近微秒耗时。`stale` 只表示完成样本至少 60 秒未更新，不代表健康；与心跳状态独立 |
| `backend_instances[].probing`、`probes` | 是否正在探测及最近 24 次已完成探测的时间和结果。较早启动的探测成功也可能因后续执行失败而不能恢复节点 |
| `waiting` | 各公开模型的等待数。排队期间尚未分配节点 |
| `events` | 最近 100 条可用性变化和调度结果，按时间从旧到新排列。只记录公开标识和事件代码，不保存请求正文、后端错误正文或私有地址 |

例如，执行中的请求可表示为 `{"id":"req-0000000000000001","model":"chat","started":"2026-12-10T00:00:00Z"}`，一次探测可表示为 `{"at":"2026-12-10T00:00:01Z","ok":true}`。历史记录只保存在进程内，重启后清空。异常页中的历史记录可与当前节点状态对照，详细请求日志按 ID 在调度器标准错误输出中查找。

### 单次请求追踪

从“推理作业”或“状态日志”点击请求 ID，或进入“请求追踪”查询 ID、查看近期记录。追踪范围从调度器接收请求到产生结果，包含实际发生的阶段，不包括向客户端写回的耗时。详情随状态快照刷新，刷新失败时标记快照过期。请求内容、回答、凭据、后端正文和内部映射均不保留。

`X-Request-ID` 对应作业和详情的 `id`、日志的 `request_id`。所有路由共用编号，故推理编号可能不连续。重启清空历史并重新编号。响应头 `X-Monitor-Session` 对应状态、列表、详情和日志的 `session`，只标识这次运行。按旧记录查询时应携带原会话头，省略时只查询当前进程。两个 GET 接口都拒绝查询参数，沿用监视器的只读访问范围。

```powershell
$base = "http://127.0.0.1:18080/api/v1/monitor/requests"
$list = Invoke-RestMethod $base
if ($list.requests.Count) {
  $id = $list.requests[0].id
  Invoke-RestMethod "$base/$id" -Headers @{"X-Monitor-Session" = $list.session} | ConvertTo-Json -Depth 8
}
```

- 列表按完成时间倒序保留 128 条。详情另可按 ID 读取处理中请求。最近淘汰的 256 个 ID 返回 410，其他未知 ID 返回 404。会话不符返回 409，页面提示快照过期。
- `started` 为 UTC 接收时刻，`elapsed_us` 为自接收起的单调时钟微秒数。相邻步骤之差表示阶段耗时。排队从 `queued` 算到获得容量的 `decision` 或终态，执行从 `dispatched` 算到 `executed`。处理中显示至本次取样的时长。通常最多 8 步，调试拦截后最多 10 步，末步 `finished` 的结果见 `outcome`。
- `decision` 按轮询起点排列候选。分配前记录健康可用性、跨模型占用和容量。选中首个符合条件的实例，其后标记未检查。每次最多 32 项，超限保留前 31 项及选中或指定的实例（已在前列则保留第 32 项）。标签超过 256 字节只展示前缀。以上截断会设置 `truncated`。排队期间未获容量的重复检查仅累计到 `unsuccessful_rechecks`。已有前序请求且定向请求不能插队或队列已满时，末步标注 `fifo`，不虚构候选检查。调用方取消会记录为 `canceled`，HTTP 错误响应保持兼容。
- 用 `go test ./internal/cluster/transport -run TestTrace -count=1` 在可控后端复现。A 持有唯一槽位，先让 B 完成一次使游标回到 A，再发短请求。释放 A 后查询短请求，仍能看到 A 已满、B 选中。另一个场景占满全部容量，检查等待、取消、队满和恢复派发。测试使用本地 HTTP 替身。

### 调度调试与人工放行

默认关闭。复制 [config.example.json](config.example.json) 并将 `debug.enabled` 设为 `true`。容量 `debug.capacity` 默认 4，允许 1–64。单次人工等待 `debug.timeout` 默认 30s，允许 1ms–5m。启动前通过环境提供 `CLUSTER_ADMIN_TOKEN`，至少 24 字节且不能与入群令牌相同。缺少有效管理员凭据时调试接口返回 404。不要将令牌写入配置文件或展示在演示屏幕上。

从本机回环访问面板，远程访问使用 HTTPS 或受控的本机转发。调试接口不接受明文远端直连，即使设置了 `CLUSTER_ALLOW_HTTP`。若反向代理从本机连接，需在入口限制访问并终止 TLS。打开“调度调试”，输入管理员令牌并连接。凭据仅保留在该面板内存中。审计日志中的主体为共享管理员身份 `admin` 或未认证的 `anonymous`，无法识别具体个人。操作记录包含时间、操作 ID、目标请求 ID、动作、进程和结果，不记录命令正文。

1. 开启调试，选择公开模型并点击“拦截下一条”。另开客户端向相同模型发送两个请求。首个完成校验并命中的请求暂停，另一个继续调度。健康探测和只读监视照常进行。定向请求也参与匹配，放行后保留原目标。
2. 在面板检查命中时间线、倒计时、调试等待数、正常排队数和执行数。放行后沿用原请求 ID，按此时的健康、容量和 FIFO 规则正常调度，最多派发一次。按 ID 在“请求追踪”查看人工等待、正常排队和执行耗时。暂停期间只有管理接口提供命中详情。
3. 再次设置规则后点击“取消请求”。原客户端收到 409 `debug_canceled`，后端未收到该请求。人工超时返回 504 `debug_timeout`，队满时消费规则并立即返回 429 `debug_queue_full`。任何一种都不降低后端健康状态。
4. “撤销规则”仅影响尚未命中的规则。“关闭调试”撤销规则并取消全部人工等待。“关闭面板”只停止浏览和轮询，规则仍有效，等待期限继续。客户端断连立即移除等待。排空时停止命中并以 503 `scheduler_shutting_down` 唤醒等待。重启清空会话、规则和历史，未完成的连接不会重放。

`GET /api/v1/debug` 和 `POST /api/v1/debug` 都需要管理员 Bearer 令牌。命令带上最近一次读取的 `session` 和 `revision`。例如在已开启的会话中发送 `{"session":"<当前进程>","revision":2,"action":"arm","model":"qwen3.5-0.8b-q8"}`。命中后重新读取状态，用新的版本号及 `waiting[].id` 发送 `release` 或 `cancel`。冲突返回 409，刷新确认后再操作。命令传输失败时请先查状态，面板不自动重发。只读监视接口不接受控制命令。详见 [OpenAPI](../../docs/api/cluster.openapi.yaml)。

启用配置时，HTTP 写期限为人工等待上限 + max(最长静态排队期限, 动态模型默认 15s) + 执行超时 + 15s。示例配置为 180s。原始推理 HTTP 连接一直保持，客户端和反向代理也要允许足够长的等待。客户端超时可能先于人工操作。日志的 `debug_ms`、`queue_ms`、`execution_ms` 分别计时，详情以 `debug_wait_us` 表示人工等待微秒数。

在 scheduler 目录运行 `go test ./internal/cluster/transport -run TestDebug -count=1 -v` 可使用可控 HTTP 后端复现，不需要真实模型。

The page shows scheduler process/readiness state separately from each backend instance's availability. It refreshes at the configured interval, offers a manual refresh, and aborts a status request after one interval so a hung request cannot block later refreshes. It uses its own last-successful reception time rather than the board clock: after three intervals without a successful snapshot it displays `状态过期`, and a failed or timed-out request displays `监视中断 / 未知`. In both cases the last successful snapshot remains explicitly labelled instead of being presented as current.

Frontend source lives in `internal/cluster/transport/web`. For UI development, start the scheduler and run `npm ci && npm run dev` in that directory; Vite serves the development page and proxies `/api` and `/v1` to `127.0.0.1:8080`. After frontend changes, run `npm run typecheck`, `npm test`, and `npm run build`, then include the synchronized `dist` output with the source changes. Go embeds this committed output, so production still runs as one process.

## Supported inference request contract

For inference, only `POST /v1/chat/completions` is supported. Query parameters and other inference endpoints are rejected.

- `model`: required, nonempty configured cluster model ID.
- `messages`: required, at least one message. Each message contains only `role` and `content`.
- `messages[].role`: `system`, `user`, or `assistant`.
- `messages[].content`: required, nonempty JSON string. Arrays and other multimodal shapes are rejected.
- `max_tokens`: optional positive integer; explicit `null` is rejected.
- `temperature`: optional number from 0 through 2 inclusive; explicit `null` is rejected.
- `top_k` (nonnegative integer), `top_p` and `min_p` (0–1), `repeat_penalty` (nonnegative), and `seed` (integer ≥ −1) are optional. Explicit nulls are invalid. Omitted fields keep backend defaults.

Every other field is rejected rather than ignored, including `stream` (even when `false`), `tools`, `tool_choice`, response-format controls, and message `tool_calls`. This service never produces a streaming response.

The backend receives only `model`, `messages`, and whichever optional parameters were supplied. `model` is replaced with the selected mapping's `backend_model`; the other supported values retain their meaning. Incoming authorization and other headers are not forwarded.

A successful response is rebuilt with a scheduler-generated ID, `object: "chat.completion"`, the public cluster model ID, text `choices`, and optional token `usage`. Backend model names, IDs, extension fields, and error bodies are not forwarded. Generated message text itself is returned unchanged.

## Errors and dispatch behavior

Errors use the JSON shape `{"error":{"message":"...","type":"..."}}` and never include backend response bodies, backend URLs, backend model paths, or instance endpoint details.

| Condition | HTTP status | `error.type` |
| --- | --- | --- |
| Invalid JSON, unsupported field/feature, invalid parameter, or oversized request | 400 | `invalid_request_error` |
| Unknown cluster model | 404 | `model_not_found` |
| Unknown endpoint | 404 | `not_found` |
| Wrong method | 405 | `invalid_request_error` |
| Model queue is full | 429 | `queue_full` |
| Wait for capacity exceeds the model's `queue_timeout` | 503 | `queue_timeout` |
| Caller canceled while waiting for capacity | 502 | `backend_unavailable` |
| Scheduler shutdown has begun | 503 | `scheduler_shutting_down` |
| Backend HTTP 4xx/5xx | Same status | `backend_error` |
| Backend connection failure | 502 | `backend_unavailable` |
| Backend redirect, invalid/oversized success response, or other invalid backend status | 502 | `backend_error` |
| Execution timeout, including response-body reading, and transport-level timeouts | 504 | `backend_timeout` |

A request is dispatched at most once. Redirects are not followed, and there is no retry after connection failure, timeout, or an HTTP backend error. Client cancellation is propagated through the backend request context, although a backend may already have performed work. A connection failure, execution timeout, or incomplete response read suspends the dispatched instance until a later health check succeeds; backend HTTP 4xx/5xx and caller cancellation or deadline do not change availability.

Each request emits one JSON log record to standard error with request ID, public model ID, dispatch flag, status, queue wait (`queue_ms`), total duration, and (when dispatched) execution duration and the dispatched instance's configured ID. Startup logs include only listen address and model count. Prompts, completions, backend URLs/model names, credentials, and backend bodies are not logged.

## Graceful shutdown

SIGINT (Ctrl+C on every platform, including Windows console events) and SIGTERM start a graceful drain: admission stops immediately, every queued waiter is woken with 503 `scheduler_shutting_down`, health polling stops and is awaited, and in-flight requests keep their reserved capacity for up to `shutdown_timeout`. A second signal, or the bound expiring, escalates to a hard stop that cancels in-flight backend executions and closes the server. Readiness (`ready` in the monitor snapshot) reports the draining state while the process can still respond.

## Verification and cross-build

```sh
cd internal/cluster/transport/web
npm ci
npm run typecheck
npm test
npm run build
cd ../../..
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/scheduler
GOOS=linux GOARCH=arm64 go build -o scheduler-linux-arm64 ./cmd/scheduler
```

Go tests use local `httptest` HTTP backends and cover mapping, strict request rejection, response/log sanitization, body and execution bounds, backend errors, connection failure, redirects, single dispatch, llama.cpp health identity, Burp-style HTML rejection, bounded/timed-out health bodies, health gating and recovery, demotion on transport failure and timeout, stale-probe handling, strict legacy/canonical configuration, and monitor HTTP contracts. Queue and capacity behavior is covered through public handler responses and observed backend HTTP requests: FIFO order from decoded request bodies, round robin across instances, per-instance capacity shared across models, independent instances, 429 `queue_full` and 503 `queue_timeout` bodies, dispatch on health recovery, queued and assigned cancellation, cancel-versus-reserve exactly-once, capacity release after backend errors, slot release before a blocked client write, and graceful drain waking queued waiters. Frontend tests use Vitest with injected fetch, clock, and timer boundaries plus Vue component tests in jsdom. They cover rendering, automatic and manual refresh, stale snapshots, monitoring-channel failure, recovery, and lifecycle cleanup; jsdom is not a real-browser E2E. Cross-building is not device or live-backend validation.

## Board acceptance status

#8 tracks the multi-backend run on this exact revision.

Current verified single-backend baseline (2026-12-09 22:48 CST, revision cc50a35): the RK3566 board completed one alpha dispatch at 2204 ms over eth0 with HTTP 200 against the Windows Qwen3.5 0.8B Q8_0 backend. See [#8 evidence](https://github.com/Cosine16/Dist-Infer/issues/8#issuecomment-7554913694).

Historical single-backend evidence (2026-12-06, board-to-PC): before this work, a scheduler on the trusted field Ethernet (`:18180`) completed one dispatch against an isolated llama.cpp loopback (`:18181`) on the PC, public model `qwen3.5-0.8b-q8`, status 200, `dispatched: true`, execution 5685 ms per the local 18:05:58 CST log. Only the two started PIDs were cleaned up. This predates bounded queues and multi-backend scheduling.

Windows baseline at ab4e9a5: CPU llama.cpp (Qwen3.5 0.8B Q8_0) on loopback returned HTTP 200 with nonempty assistant text for one dispatch in 2415 ms.

A later ECS x86_64 loopback baseline (SmolLM2-135M, HTTP 200, one dispatch in 281 ms) supplements this evidence.

## Deliberately out of scope

Chat requests use round robin, not load-based selection. Streaming, tools, multimodal input and persistent inference jobs are not supported. Management authentication does not protect the chat endpoint.

Linux: [ECS installation, packaging and releases](../../docs/guides/linux-release.md). Open the embedded API reference at `/docs/`.

### Manager heartbeats

The Manager uses the persistent `id` in its data directory's `config.json`.
Set `"deviceKind": "board"` for a development board. Other choices are
`pc` (default on Windows and macOS) and `server` (default elsewhere).
The heartbeat includes the runtime architecture and logical CPU count.
Managers that send empty heartbeats remain compatible.

Each accepted registration, heartbeat or service sync renews the lease on
the Scheduler's clock. Both thresholds measure time since that receipt.
Allow for the Manager's 10-second reporting interval and network delays.
At expiry the Scheduler withdraws routes and lets active requests drain.
At the offline threshold the device remains visible with its last reported
public services and model aliases. Only a fresh service sync can republish
routes. A heartbeat alone never restores service readiness. Removing a node
clears its inventory. Static devices have no Manager heartbeat.
