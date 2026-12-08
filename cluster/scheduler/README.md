# Inference scheduler: static instances and health

A standard-library Go HTTP service that forwards nonstreaming text chat requests to **already-running** OpenAI-compatible backends. It does not start or stop inference processes. Each request is dispatched to the first configured healthy instance mapped to the requested model; queues and capacity scheduling belong to later work.

For the module map, request/monitor reading paths, and maintainer verification boundaries, see the [cluster maintainer guide (中文)](../../docs/guides/cluster-maintainer.md).

## Run locally

Go 1.22 or newer is required; there are no third-party module dependencies.

```sh
cd cluster/scheduler
go test ./...
go run ./cmd/scheduler -config ./config.example.json
```

With the workspace's portable Windows toolchain, replace `go` with the absolute executable, for example:

```powershell
$go = "D:\workspace\exp-AIoT-rk3566\.cache\go1.27.4\go\bin\go.exe"
& $go test ./...
& $go run ./cmd/scheduler -config ./config.example.json
```

Open `http://127.0.0.1:8080/` for the embedded single-instance monitor. No separate frontend server or package installation is required.

Edit a copy of `config.example.json` so `backends[].url` points to the running backend's full chat-completions endpoint. Set each `backend_model` to the model name or alias expected by that backend. The scheduler sends this value only to the backend; it never returns or logs it.

```sh
curl http://127.0.0.1:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen3.5-0.8b-q8","messages":[{"role":"user","content":"Say hello."}],"max_tokens":64,"temperature":0.2}'
```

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
| `monitor.instance_id` | No | `"default"`; nonempty stable instance identity without surrounding whitespace |
| `monitor.refresh_interval` | No | `"5s"`; positive Go duration string |
| `backends` | Yes | At least one static instance |
| `backends[].id` | Yes | Unique public safe label: ASCII letters, digits, dots, underscores, and hyphens, with at least one letter or digit. IDs appear in monitor status and request logs |
| `backends[].url` | Yes | Absolute `http` or `https` chat-completions URL with a nonempty host. Numeric ports must be 1–65535. An omitted port uses the scheme default. Userinfo, queries, and fragments are disallowed |
| `backends[].health_path` | No | `"/health"`; root-relative URI path on the same origin with a single leading `/`. Queries, fragments, backslashes (raw or percent-encoded), scheme-relative or absolute URLs, invalid percent escapes, empty strings, and explicit `null` are rejected. Valid percent-encoded segments are sent exactly once |
| `models` | Yes | At least one mapping; public `id` values must be unique |
| `models[].id` | Yes | Nonempty cluster model ID without surrounding whitespace |
| `models[].backends` | Yes | At least one mapping; each instance may appear at most once per model. The configured order is the selection order |
| `models[].backends[].instance_id` | Yes | A configured `backends[].id` |
| `models[].backends[].backend_model` | Yes | Nonblank backend model name; may be a local backend path |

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

`backend.health_path` is optional and follows the same rules and default as `backends[].health_path`. Each `models[].backend_model` maps the public model to the `default` instance. Both forms normalize into the same runtime instance/model mapping, so behavior below is identical for either input.

The example binds only to loopback. A field-network address such as `192.168.50.2:8080` must be configured explicitly. This slice has no authentication, TLS, or source allowlist; do not expose it to untrusted networks. Configuring an address does not change firewall or network settings.

The HTTP server also uses 5-second read-header, 15-second request-read, and 60-second idle timeouts. Its write timeout is the configured execution timeout plus 15 seconds. Successful backend responses are limited to 4 MiB.

## Inference instances and health

Every configured instance owns one health state, shared by all models that map to it, and every instance starts **unavailable**. The scheduler probes each instance with a bounded `GET` to its health URL (the instance origin plus its health path): only a 2xx status counts as healthy, redirects are not followed, and the observation completes on the response headers — the body is closed unread, so a stalled payload cannot delay recovery. The first check runs as soon as the process starts and repeats every `health_check_interval`, each probe bounded by `health_check_timeout`. At most one probe per instance runs at a time, and a slow instance never delays probes of other instances or HTTP requests.

A chat request is dispatched to the first configured healthy instance mapped to the requested model, using that mapping's `backend_model`. When no mapped instance is healthy the request fails with 503 `backend_unavailable` and nothing is dispatched; an unknown public model remains 404 `model_not_found`.

A connection failure, an execution timeout (including a stalled response body), or an incomplete transport-level read suspends the dispatched instance: it receives no further requests until a health check started after the failure succeeds. A probe that began before the failure is stale and cannot mark the instance healthy. Backend HTTP 4xx/5xx responses, chat redirects, and caller cancellation or deadlines leave availability unchanged; a caller-imposed deadline still produces the established 504 `backend_timeout` response. Health polling runs only under the process lifecycle: it starts with the server and is canceled and awaited when the server stops.

## Single-instance monitor

The scheduler serves the browser page at `GET /`, its module at `GET /monitor.mjs`, and a read-only snapshot at `GET /api/v1/monitor/status`. Monitor endpoints reject query parameters and methods other than GET.

The snapshot contains the configured instance ID, `alive`, `ready`, `observed_at`, `refresh_interval_ms`, a configuration summary containing only public model IDs and their count, and `backend_instances`: one sparse entry per configured inference instance with its public `instance_id` and current `available` flag, in configured order. `alive` means the status API responded; `ready` means configuration loaded and the HTTP service can accept requests. Neither value asserts inference-backend or model health; per-instance `available` reflects the health gate at observation time. Backend URLs, health paths, and backend model names are not exposed.

The page refreshes at the configured interval and aborts a status request after one interval so a hung request cannot block later refreshes. It uses its own last-successful reception time rather than the board clock: after three intervals without a successful snapshot it displays `状态过期`, and a failed or timed-out request displays `监视中断 / 未知`. In both cases the last successful snapshot remains explicitly labelled instead of being presented as current.

## Supported inference request contract

For inference, only `POST /v1/chat/completions` is supported. Query parameters and other inference endpoints are rejected.

- `model`: required, nonempty configured cluster model ID.
- `messages`: required, at least one message. Each message contains only `role` and `content`.
- `messages[].role`: `system`, `user`, or `assistant`.
- `messages[].content`: required, nonempty JSON string. Arrays and other multimodal shapes are rejected.
- `max_tokens`: optional positive integer; explicit `null` is rejected.
- `temperature`: optional number from 0 through 2 inclusive; explicit `null` is rejected.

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
| No healthy instance mapped to the model | 503 | `backend_unavailable` |
| Backend HTTP 4xx/5xx | Same status | `backend_error` |
| Backend connection failure | 502 | `backend_unavailable` |
| Backend redirect, invalid/oversized success response, or other invalid backend status | 502 | `backend_error` |
| Execution timeout, including response-body reading, and transport-level timeouts | 504 | `backend_timeout` |

A request is dispatched at most once. Redirects are not followed, and there is no retry after connection failure, timeout, or an HTTP backend error. Client cancellation is propagated through the backend request context, although a backend may already have performed work. A connection failure, execution timeout, or incomplete response read suspends the dispatched instance until a later health check succeeds; backend HTTP 4xx/5xx and caller cancellation or deadline do not change availability.

Each request emits one JSON log record to standard error with request ID, public model ID, dispatch flag, status, total duration, and (when dispatched) execution duration and the dispatched instance's configured ID. Startup logs include only listen address and model count. Prompts, completions, backend URLs/model names, credentials, and backend bodies are not logged.

## Verification and cross-build

```sh
go test ./...
go test -race ./...
go vet ./...
node --test internal/scheduler/monitor.test.mjs
go build ./cmd/scheduler
GOOS=linux GOARCH=arm64 go build -o scheduler-linux-arm64 ./cmd/scheduler
```

Go tests use local `httptest` HTTP backends and cover mapping, strict request rejection, response/log sanitization, body and execution bounds, backend errors, connection failure, redirects, single dispatch, health gating and recovery, demotion on transport failure and timeout, stale-probe handling, strict legacy/canonical configuration, and monitor HTTP contracts. Browser tests use Node's built-in test runner with injected fetch, clock, and timer boundaries to cover rendering, automatic refresh, stale snapshots, and monitoring-channel failure. Cross-building is not device or live-backend validation.

## Deliberately out of scope

Request queues, configured capacity, concurrency scheduling, round robin or load-based selection, persistent jobs, graceful drain, remote lifecycle control, authentication/TLS, streaming, tools, and multimodal input belong to later work. Selection is static — the first configured healthy instance wins — and node monitoring is not part of this slice.
