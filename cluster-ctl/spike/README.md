# Windows 笔记本本地推理部署

在仓库根目录使用 PowerShell 7 和 Go 1.22 或更高版本。以下流程针对 Windows x64 的 CPU 后端，无需独显、开发板、Node.js 或独立前端服务。首次下载需要联网，缓存与解压目录需要额外磁盘空间。

| 进程 | 本机地址 | 职责 |
| --- | --- | --- |
| llama.cpp | `127.0.0.1:8081` | 加载 Qwen3.5 0.8B Q8_0，提供健康检查和推理 |
| Go 调度器 | `127.0.0.1:8080` | 托管 Vue 监视器、探测后端、接收推理请求 |

仅查看监视器可直接执行第 3 步。没有后端时节点显示不可用，调度器仍可正常响应。调度器不会启动模型服务。

## 1. 准备本地缓存

使用 [llama.cpp b12758 的 Windows CPU x64 发行包](https://github.com/ggml-org/llama.cpp/releases/tag/b12758) 和 [模型文件](https://huggingface.co/ggml-org/Qwen3.5-0.8B-GGUF/blob/main/Qwen3.5-0.8B-Q8_0.gguf)。下列命令用于首次安装。已有缓存可跳过下载，脚本每次启动都会核对模型 SHA-256。保留解压后的 DLL，勿将模型或二进制提交到 Git。

```powershell
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Path .cache -Force | Out-Null
$zip = '.cache/llama-b12758-win-cpu-x64.zip'
$model = '.cache/Qwen3.5-0.8B-Q8_0.gguf'
Invoke-WebRequest 'https://github.com/ggml-org/llama.cpp/releases/download/b12758/llama-b12758-bin-win-cpu-x64.zip' -OutFile $zip
if ((Get-FileHash $zip -Algorithm SHA256).Hash -ne 'CC705FEB715DD11E2710007710D878E19E16A5A6F6A8D003BF9DDA6DED4FE6C8') { throw 'llama.cpp checksum mismatch' }
Expand-Archive -LiteralPath $zip -DestinationPath .cache/llama-b12758
Invoke-WebRequest 'https://huggingface.co/ggml-org/Qwen3.5-0.8B-GGUF/resolve/main/Qwen3.5-0.8B-Q8_0.gguf' -OutFile $model
```

## 2. 终端 A 启动推理服务

```powershell
$env:LLAMA_ARG_REASONING = 'off'
./cluster-ctl/spike/start-inference.ps1 -ListenAddress 127.0.0.1 -Port 8081
```

示例仅在此终端关闭思考模式，避免短回复预算被思考过程用尽。脚本固定使用 2048 token 上下文、一个并发槽位、CPU 推理。缓存位于别处时可传入 `-Server` 和 `-Model` 的完整路径。

## 3. 终端 B 验证健康并启动调度器

```powershell
Invoke-RestMethod http://127.0.0.1:8081/health -NoProxy
go run ./cluster-ctl/scheduler/cmd/scheduler -config ./cluster-ctl/scheduler/config.example.json
```

模型加载完成后健康检查应返回 JSON 且 `status` 为 `ok`。打开 [本地监视器](http://127.0.0.1:8080/)，等待首次探测和刷新，确认 `local-llm` 可用。

## 4. 终端 C 通过调度器发送请求

```powershell
$base = 'http://127.0.0.1:8080'
$body = '{"model":"qwen3.5-0.8b-q8","messages":[{"role":"user","content":"Say hello in one short sentence."}],"max_tokens":128,"temperature":0.2}'
$reply = Invoke-RestMethod "$base/v1/chat/completions" -Method Post -ContentType application/json -Body $body -NoProxy -ResponseHeadersVariable headers -TimeoutSec 150
$reply.choices[0].message.content
$id = $headers['X-Request-ID'][0]
(Invoke-RestMethod "$base/api/v1/monitor/status" -NoProxy).events | Where-Object id -EQ $id
```

验收时确认回答非空，且相同请求 ID 的事件为 `completed`。短请求可能在页面刷新前完成，可在状态日志中核对。停止时先在 B、再在 A 按 Ctrl+C。

## 排障与扩展

- 节点不可用时检查模型加载日志、端口和健康响应。端口被占用时另选空闲端口，复制并修改[调度配置](../scheduler/config.example.json)后重启。调度器地址由 `listen_address` 决定，后端端口须与 `backends[].url` 一致。
- HTTP 200 但正文为空时检查生成预算与思考模式。队列超时需核对可用实例和容量。请求格式、错误码和多实例映射见[调度器文档](../scheduler/README.md)。
- 验证两个节点时，可在内存允许的情况下另开终端，重复第 2 步并改用 8082。配置中添加唯一的实例 ID 和对应 URL，在同一公开模型下增加该实例的映射。重启调度器后确认两个实例均可用，再连续发送请求检查轮询。
- 两项服务均无内置认证和 TLS。示例只绑定回环地址。跨机实验应使用隔离的可信网络，按实际网卡地址配置监听和访问限制，分别验证路由、防火墙和健康接口。此流程不包含 RK3566 板端模型安装或生产环境加固。

## 本机验证记录

2026-12-16 在 Windows x64 上使用上述版本的缓存文件和启动参数，使用回环端口 28180、28181。调度器探测到可用实例，监视器首页返回 HTTP 200，单次请求获得非空文本，响应头与完成事件的请求 ID 一致。该次执行耗时 2469 毫秒，仅作为连通性验证。未在此次测试中验证跨机访问。
