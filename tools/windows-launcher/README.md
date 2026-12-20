# Dist-Infer Windows 启动器

## Windows x64 免安装版

下载 Release 中的 Dist-Infer-Windows-x64.exe 和同名 .sha256 文件。用 PowerShell 执行 `Get-FileHash .\Dist-Infer-Windows-x64.exe -Algorithm SHA256` 对照摘要。程序未做代码签名。每台机器放到独立、可写、可信的本地目录，双击打开。首次运行会临时解包，请留出磁盘空间。无需安装 Python、Go、Node 或 llama.cpp。程序内置 CPU 版 llama.cpp b12758、Go 调度器、Vue 页面和示例配置，不含模型。推荐模型可在首次使用时下载，也可选已有 GGUF。默认每个实例使用 CPU、2048 上下文、单并发，并关闭思考模式以便在测试问答的输出预算内返回正文。停止时会直接终止本窗口启动的服务，Windows 可能记录退出码 1。

1. 单机保持默认主机设置。选好模型，点「启动」。等待可用实例显示 1 / 1，再测试问答或进入管理面板。
2. 双机先在 B 打开「节点设置」，选择工作机，填 B 自己的专网 IPv4 和推理端口，例如 192.168.50.2 和 8081，保存后启动。仅在已隔离、只允许 A 连接 B 推理端口的专网使用，服务没有鉴权。启动器不更改防火墙。
3. A 选择主机，工作机地址填 192.168.50.2:8081，多台以英文逗号分隔。推理端口与调度器端口不得相同。保存、选用同一模型并启动。默认调度器只监听 127.0.0.1:8080。两端正常时显示 2 / 2。工作机不需要填写 A 的地址。
4. 接入使用静态列表。A 负责健康检查和请求分配，B 不向 A 注册。增减节点或换地址要停止 A、修改保存并重新启动。健康检查会自动更新已配置节点的可用状态。普通双击只打开窗口。选好模型和节点后，也可用 `Dist-Infer-Windows-x64.exe --start` 打开并启动。
5. 节点设置保存在 EXE 旁的 node.json。主机每次启动重新生成 scheduler.generated.json，请勿在其中保存手写配置。默认只用回环，可选 RFC 1918 专网地址。自定义下载源、代理、别名可将启动器示例 config.example.json 的相应字段写入同目录 config.json。免安装版始终使用内置程序和静态调度模板，node.json 优先。

## 源码运行与打包

Windows x64 构建使用 Go、Python 3.13 x64（带 Tk）、PyInstaller 6.22.3 和 Visual Studio x64 CRT 可再发行目录。仓库根目录执行以下命令，替换 CRT 目录为实际安装路径。

```powershell
python -m pip install pyinstaller==6.22.3
python tools/windows-launcher/build.py --crt "C:/Program Files/Microsoft Visual Studio/18/Community/VC/Redist/MSVC/14.52.37025/x64/Microsoft.VC145.CRT"
```

产物在 .cache/portable。脚本只选取必要程序、DLL、许可证和示例配置，下载并校验固定版本 llama.cpp 与许可证，可用 --llama 指定相同版本的本地 zip。源码直接运行的准备步骤如下。

安装带 Tk 的 Windows Python 3.10+，确认 .pyw 关联 pythonw.exe。A 主机在仓库根目录用与 go.work 匹配的 Go 构建调度器，已提交的 Vue 页面会一起嵌入。

```powershell
New-Item -ItemType Directory -Force .cache
go build -o .cache/scheduler.exe ./cluster-ctl/scheduler/cmd/scheduler
Copy-Item tools/windows-launcher/config.example.json tools/windows-launcher/config.json
```

把 Windows llama.cpp 发行包连同 DLL 解压至仓库 .cache/llama。单机使用默认路径时可省略复制配置，启动器自动读取示例。自定义时编辑 config.json，相对路径以启动器目录为基准，绝对路径可用正斜杠。B 只需启动器目录、配置和 llama.cpp。不要提交本机配置、模型或程序。

## 下载和使用模型

1. 双击 app.pyw 打开「运行概览」。没有模型时，点「选择文件」使用已有 GGUF，或点「下载推荐模型」前往下载页。选择外部文件只检查 GGUF 文件头并记住路径，不会复制或删除原件。
2. 「模型与存储 → 下载模型」默认推荐 Qwen3.5-0.8B Q8_0。点「开始下载」只保存到本机，SHA-256 校验通过后自动选中。展开「高级选项」可切换官方 Hugging Face 或镜像（默认 hf-mirror.com），代理输入仅本次生效。
3. 「存储位置」默认是启动器下的 downloads。更换目录记入 storage.json，不会搬移文件。切回原目录即可管理旧下载。「本机模型」展示当前目录受管理的下载及本机外部选择，显示文件名、大小和状态。选择写入 selection.json。无选择时尝试 config.json 中的 model 或可用下载。以上本机文件均已忽略。
4. 点「启动」。主机调度器响应后，可点「打开管理面板」进入已有 Vue 首页。实例可用时点「发送测试」，回答显示在下方。工作机概览只提供推理服务和模型操作。停止或正常关窗只终止本窗口启动的服务，强制结束可能遗留进程或临时文件。
5. 停止后进入「本机模型」，点「删除…」才显示下列三项。检查勾选范围后点「确认删除」，无法撤销。

### 删除范围与恢复

| 勾选项 | 默认 | 效果 |
| --- | --- | --- |
| 模型文件 | 删除 | 删除选中的受管理 GGUF，释放磁盘空间 |
| 模型配置 | 保留 | 勾选会移除该模型下载时保存的 alias，此后启动回退到全局 alias |
| 下载记录 | 删除 | 清除该模型的仓库相对路径和校验摘要 |

三项可独立勾选。保留的配置或记录仍在列表中，文件缺失时不可启动，可重新下载同名模型或勾选剩余项清理。重下会复用保留的别名并更新下载记录。若调整了全局 alias，请清除旧模型配置以使用新别名。

启动器在模型旁保存同名 .gguf.launcher.json。即使只保留 GGUF 也会保留最小文件身份信息，便于后续安全管理。旧版默认目录内配套身份记录仍匹配的模型可继续使用。文件丢失且无记录时无法恢复归属。手动放入的文件不会自动接管，可通过 config.json 的 model 指定。文件身份、大小或修改时间不匹配时禁止删除，运行时停用管理按钮。不要手动改写配套文件或在多个窗口同时管理同一目录。全局 config.json、调度器配置和可下载目录清单不属于删除范围。

### 运行日志

左侧「日志查看」下的启动器、调度器和推理服务各保留本窗口最近 200 条消息，按来源、时间和级别标识。点击「打开日志文件夹」查看 logs/launcher.log，单文件约 512 KiB，另保留 3 份轮转备份。日志记录启停、目录切换、下载与删除结果、异常类型和可用错误码。调度器按真实 JSON 完成事件展示 HTTP 状态、分配结果、排队和执行毫秒数，过滤无模型且未分配的成功请求。匿名实例编号按当前进程首次出现顺序编排，与拓扑设备编号无关。没有实时入队事件，无法据此还原实时队列或具体失败原因。推理服务只提取已识别的加载失败、内存不足、端口占用等类别和退出码，未记录原始命令行、代理凭据、问答内容或完整堆栈。未知子进程错误可能只有退出码。界面会显示本机目录，分享屏幕时请留意。

在此目录使用 Windows Python 3.11+ 执行 `python -m unittest -v` 可运行临时样例测试，无需联网。

### 下载设置

修改 config.json 后重新打开窗口。proxy 留空沿用系统或环境代理，指定 HTTP 代理可填 http://127.0.0.1:7890，仅用于 HTTPS 模型下载。mirror 可换为兼容 Hugging Face 路径的 HTTPS 镜像。downloads 的每个键是仓库名加 /resolve/main/ 和文件名，值为来自可信发布方的 SHA-256 十六进制摘要。文件名须唯一。只支持公开单文件 GGUF，失败需重新下载，不支持断点续传。关闭窗口会请求取消，可能需要等待网络读取结束。

切换模型不会自动修改调度配置。使用其他模型请同步调整两端 alias 和 A 的静态模型映射。下载成功只说明文件通过校验，运行仍需 llama.cpp 支持该模型并有足够内存。

## 源码模式的手写配置（可选）

未保存节点设置时可使用下列手写调度器配置。保存 node.json 后改用上述静态生成方式。

- 单机只运行 A。默认 host 使用现有 config.example.json，调度器监听回环 8080，本机推理监听回环 8081。测试用第一个静态模型的 id，alias 应与对应的 backend_model 一致。
- 双机时 B 将 role 改为 worker，bind 填 B 的专网 IPv4，port 保持 8081。B 只需要推理程序和模型，忽略两个 scheduler 字段。仅在已隔离且只允许 A 连接 B 推理端口的可信专网使用，服务没有鉴权。不要开放公网。启动器不修改防火墙或部署。
- A 复制 cluster-ctl/scheduler/config.example.json 到启动器目录的 scheduler.local.json，把 config.json 的 scheduler_config 改为 scheduler.local.json。保留本地后端，在顶层 backends 追加下面的对象，将示例地址换成 B 的专网地址。

```json
{"id":"worker","url":"http://192.168.50.2:8081/v1/chat/completions","health_path":"/health","max_concurrency":1}
```

在 models[0].backends 追加 `{"instance_id":"worker","backend_model":"qwen3.5-0.8b-q8"}`。两端使用相同模型和别名。A 调度器仍使用回环 IPv4。

双机先启动 B，等工作机就绪再启动 A。A 每两秒刷新全部后端的可用数，单机预期 1 / 1，双机预期 2 / 2。一次问答只调度到一个实例。先停 A 再停 B。
