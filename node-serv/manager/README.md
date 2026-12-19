# 节点 Manager：从入群到第一次对话

Manager 在实际运行模型的机器上常驻。浏览器只访问 Scheduler。Manager 通过本机 HTTP 调用 [llmfit](https://github.com/AlexsJones/llmfit) 做硬件检测、目录推荐和资源估算；不复刻评分算法。下载由 Manager 发起，以便暂停、续传和校验。Scheduler 直接访问独立的 llama-server，不经过 Manager 转发推理。

## Windows 单机联调（PowerShell 7，从仓库根目录执行）

需要 Go 1.22+。以下启动一个仅动态节点的 Scheduler；已有静态配置也能使用相同的令牌启用管理接口。前端已经嵌入，无需单独运行开发服务器。

```powershell
New-Item -ItemType Directory -Force .cache | Out-Null
go build -o .cache/manager.exe ./node-serv/manager/cmd/manager
go build -o .cache/scheduler.exe ./cluster-ctl/scheduler/cmd/scheduler
$env:CLUSTER_JOIN_TOKEN = [guid]::NewGuid().ToString("N")
$env:CLUSTER_ADMIN_TOKEN = [guid]::NewGuid().ToString("N")
$env:MANAGER_TOKEN = [guid]::NewGuid().ToString("N")
$dir = ".cache/node-demo"
.cache/manager.exe init -dir $dir -backend cpu
.cache/manager.exe join -dir $dir -server http://127.0.0.1:8080
$ctl = Start-Process .cache/scheduler.exe -ArgumentList '-config node-serv/manager/configs/scheduler.json' -PassThru -WindowStyle Hidden
$env:CLUSTER_ADMIN_TOKEN | Set-Clipboard
.cache/manager.exe serve -dir $dir
```

打开 <http://127.0.0.1:8080/>，点击带 manager 标签的节点 → **节点管理**，粘贴管理员令牌。只在可信终端复制令牌，使用后清空剪贴板。Ctrl+C 停止节点，`Stop-Process -Id $ctl.Id` 停止本例启动的 Scheduler。重启时保留同一组令牌，不要重新生成。生产环境分别向进程注入所需密钥，不依赖剪贴板。

- **无网络预装**：`init -offline` 只建目录和配置，可在配置中用绝对路径指定 `llmfit`、`llamaServer`，或稍后从环境设置安装。默认先查指定路径、已安装目录、PATH。自动安装固定 llmfit v1.1.26 和 llama.cpp b13413，验证内置 SHA-256。Windows amd64 使用 ZIP，Linux amd64/arm64 使用 Ubuntu / GNU 包，需要 tar。auto 用 vulkaninfo 检查 Vulkan，否则选 CPU；可指定 cpu、vulkan，CUDA 版可用外部路径。代理使用 HTTPS_PROXY。
- **选模型**：模型市场按节点硬件排序，选择版本后核对仓库与文件。没有 GGUF 来源时填写 Hugging Face 的 `组织/仓库` 与真实文件名。ModelScope 使用 master；在本地 config.json 的 sources 增加 HTTPS 镜像名和基地址可使用兼容 Hugging Face 的 main 路径。只支持公开仓库顶层的单文件 GGUF，不支持分片拼接、私有仓库或自动下载视觉投影文件。下载时可附带 sha256。仅检查 GGUF 头不能保证完整，最终以加载成功为准。
- **部署**：只下载或进入部署向导，确认参数、公开模型名及端口。首次测试建议 CPU、一个并发槽、2048 上下文。端口 0 从 18081 分配；打开“加入调度”才会出现在拓扑服务中。也可把文件放到数据目录下的 models，再扫描、创建方案、创建并启动实例。浏览器关闭不取消已发起的任务，但向导后续步骤需回到页面继续。
- **管理**：可保存多个方案。编辑方案不会改变当前进程，重启实例应用新快照。采样参数作为 llama-server 默认值，客户端可覆盖。运行中先停止再编辑实例；先删实例，再删方案，最后删文件。日志只记录状态变化，不返回进程原始输出。指标返回无标签的 llama.cpp 指标行。
- **独立运行**：不执行 join 即可直接调用节点 API。doctor/status 显示本地依赖和持久化计数。join、leave 修改配置，重启 Manager 生效。一个数据目录只运行一个 Manager，勿在运行中另行初始化。

## 网络与认证

| 通道 | 凭据和边界 |
| --- | --- |
| 浏览器 → Scheduler | 只读拓扑和原推理接口保持原语义；管理接口使用 CLUSTER_ADMIN_TOKEN |
| Manager → Scheduler | 注册用 CLUSTER_JOIN_TOKEN，随后心跳和同步用每节点独立的 MANAGER_TOKEN |
| Scheduler → Manager | 以注册连接的对端 IP 和声明端口回连，注入节点令牌，不转发管理员令牌 |
| Manager → llmfit | 固定 127.0.0.1，默认 8787，不向外代理原始服务 |
| Scheduler → llama-server | 直连节点推理端口，当前为 HTTP；用防火墙或隔离网络限制到 Scheduler |

各令牌至少 24 字符且互不相同。未设置管理员令牌和加入令牌时 Scheduler 不挂载管理接口。节点身份、加入令牌、模型来源均只应交给可信维护者；有加入权限的节点能发布模型并收到该模型的推理请求。Scheduler 的成员及移除记录在内存中，重启后重新注册。移除不等于永久吊销：长期撤权需轮换加入令牌。节点不能隔着不支持反向连接的 NAT 或 HTTP 反向代理注册。

跨机器时把 Scheduler 的 listen_address、Manager 的 listen 和推理 bind 分别改为可达地址。管理 HTTPS 配置 Scheduler 环境变量 CLUSTER_TLS_CERT / CLUSTER_TLS_KEY，Manager 配置 certificate / key，证书须受信任并覆盖实际访问 IP。非回环的明文推理 bind 需要 Manager 配置 allowHTTP=true；若管理面也使用明文，另需 Scheduler 设置 CLUSTER_ALLOW_HTTP=1。请勿暴露到公网。配置变更需重启。

## HTTP 契约与状态

[Manager OpenAPI](../../docs/api/manager.openapi.yaml) · [Scheduler OpenAPI](../../docs/api/cluster.openapi.yaml)。JSON，Authorization: Bearer。Manager 前缀 `/api/v1`；浏览器管理同一资源时将前缀替换为 `/api/v1/nodes/{nodeId}`。示例：

```http
GET /api/v1/nodes/{nodeId}/catalog/recommendations?limit=10
GET /api/v1/nodes/{nodeId}/catalog/{id}/variants
POST /api/v1/nodes/{nodeId}/downloads
Content-Type: application/json
Authorization: Bearer <admin>

{"source":"hf","repo":"ggml-org/tiny-llamas","file":"stories260K.gguf"}
```

示例小模型仅用于验证下载。目录 id 取自响应，不是文件名。下载、安装和进程操作返回 202 与任务 id；轮询 GET /tasks/{id} 或订阅 GET /tasks/events（每秒一份任务数组，断流时回退轮询）。下载支持 running → pausing → paused → resume、canceling → canceled 和 failed → retry。服务端不支持 Range 时从头下载。完成任务的 modelId 用于新建方案：

```json
{"name":"CPU","runtime":"llamacpp","modelId":"<modelId>",
 "startup":{"contextSize":2048,"parallel":1,"threads":4,"gpuLayers":0,"batchSize":128,"flashAttention":false,"cacheTypeK":"f16","cacheTypeV":"f16"},
 "sampling":{"temperature":0.7,"topK":40,"topP":0.9,"minP":0.05,"repeatPenalty":1.1,"maxTokens":512,"seed":-1}}
```

POST /instances 使用 `{"profileId":"<id>","publicModel":"chat","port":0,"schedulable":true,"autoStart":true}`。POST /instances/{id}/start 后等待 running。资源未知、已有实例或估计不足时返回 409，确认风险后可加 ?force=true。端口冲突不可绕过。多个相同 publicModel 共享轮转队列。停止时撤销调度并等待已分派请求，最多约 30 秒，再终止子进程；强制停止跳过等待。绕过调度器直连的请求不计入排空。

每 10 秒心跳和全量同步，状态变化主动同步。超过 35 秒未续租后在下一次检查撤出。SQLite 保存任务、模型、方案和实例快照；重启恢复 autoStart 且之前期望运行的实例，手动停止保持停止。运行中意外退出最多重试两次。硬杀 Manager 可能遗留子进程，需要检查端口。

验证：`go test ./node-serv/manager/... ./cluster-ctl/scheduler/...`；在 [web](../../cluster-ctl/scheduler/internal/cluster/transport/web/) 运行 npm run typecheck、npm test、npm run build 后重新构建 Scheduler。
