# DistInfer Standalone（Windows x64）原始 ZIP 分卷说明

## 1. 源包与分卷信息

- 源 ZIP 文件名：`DistInfer-Standalone-Windows-x64.zip`
- 版本：`0.1.0`
- 整体预期 SHA-256（工作根目录 `SHA256SUMS` 中 `DistInfer-Standalone-Windows-x64.zip` 条目）：

  ```text
  6b03ec02424ae80529bfd80ca73919dcaa17fd6dbb7cf826fea268e1e6f223a7
  ```

- 整体实测 SHA-256（以 4 MiB 缓冲区流式读取源 ZIP 计算，并与源文件字节数交叉核对）：

  ```text
  6b03ec02424ae80529bfd80ca73919dcaa17fd6dbb7cf826fea268e1e6f223a7
  ```

- 预期与实测一致，根 `SHA256SUMS` 中存在该 Windows Standalone 条目（根文件还包含 Provider、Client 和 Linux Scheduler 条目）。
- 源 ZIP 总大小：`430315806` 字节（`430,315,806` bytes）。
- 分卷方式：直接按源 ZIP 原始字节流顺序切分，**不重新压缩、不修改任何字节**。
- 分卷编号与大小规则：文件名为 `DistInfer-Standalone-Windows-x64.zip.001` 至 `.011`（三位连续编号）。每卷严格 `40 MiB = 40 × 1024 × 1024 = 41943040` 字节，最后一卷可不足。本包共 **11 卷**：第 1–10 卷各 `41943040` 字节，第 11 卷（最后一卷）为 `10885406` 字节。
- 分卷清单（本目录 `SHA256SUMS` 同时记录以下内容）：

  | 分卷文件 | 大小（字节） | SHA-256 |
  | --- | ---: | --- |
  | `DistInfer-Standalone-Windows-x64.zip.001` | 41943040 | `2e53164bdea3be768b0b05bf08550a0aee1f5bd75b2d7989d5a077d8bc68d3ad` |
  | `DistInfer-Standalone-Windows-x64.zip.002` | 41943040 | `cc5f1a9f13324bfc48780c16ea15c733e7be4730d3856947a5fc317100b5e300` |
  | `DistInfer-Standalone-Windows-x64.zip.003` | 41943040 | `43e4dae2ec4e9bc3dca9454573b1cc63b2d2aedc7490d293f48f4ab39dc1598c` |
  | `DistInfer-Standalone-Windows-x64.zip.004` | 41943040 | `b04fe7aab77e12099578241dcd26e0deab488c5ba2938618403fc1672ea84c2b` |
  | `DistInfer-Standalone-Windows-x64.zip.005` | 41943040 | `8bb61df7e9a65af1ad5ab752661e9fef9cbb8783ef49325dbd9acdad37244a90` |
  | `DistInfer-Standalone-Windows-x64.zip.006` | 41943040 | `d3ca11cb38338721a4fc07d42c7db3a4328a849a9731a1b251e9043b49e94b8e` |
  | `DistInfer-Standalone-Windows-x64.zip.007` | 41943040 | `d7c67fee8c5dabd1486c851e62f8d48f3b2b3df9b222317071a3aa8d4258d14c` |
  | `DistInfer-Standalone-Windows-x64.zip.008` | 41943040 | `d63987945a89ea6b01c31cac81c2a3d14862f96876f1b6973a9d2a62bd34dc26` |
  | `DistInfer-Standalone-Windows-x64.zip.009` | 41943040 | `2c52152ab0dd0ef55060d24bb236622f5bb9c12cc53452203febf05c7cdb05d1` |
  | `DistInfer-Standalone-Windows-x64.zip.010` | 41943040 | `3ec2a50a0f01b1b8d3bd20b30afec07d957fa87e5baf1b552f76b1d96fed247e` |
  | `DistInfer-Standalone-Windows-x64.zip.011` | 10885406 | `2c843844a2ad81caaf51822d28051659d2362c2c999d3e56b81524d6e269c565` |

## 2. 分卷校验

### 有 `sha256sum` 的环境（Git Bash、WSL、Linux 等）

从工作根目录（`parts/` 的上一级）执行：

```bash
cd parts && sha256sum -c SHA256SUMS
```

如果当前已经位于 `parts/` 目录内，直接执行：

```bash
sha256sum -c SHA256SUMS
```

应看到全部 11 个分卷均为 `OK`。`SHA256SUMS` 中每行格式为 `<64位小写SHA256><两个空格><分卷文件名>`，不含目录前缀。

### Windows PowerShell（无 `sha256sum` 时）

在 `parts/` 目录内执行：

```powershell
Get-Content -LiteralPath .\SHA256SUMS | ForEach-Object {
  if ($_ -notmatch '^([0-9a-fA-F]{64})\s+\*?(.+)$') { throw "无法解析行：$_" }
  $expectedHash = $Matches[1].ToLowerInvariant()
  $fileName = $Matches[2]
  $actualHash = (Get-FileHash -LiteralPath $fileName -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($actualHash -ne $expectedHash) { throw "分卷校验失败：$fileName" }
  Write-Host "OK: $fileName"
}
```

## 3. Windows 7-Zip 从 `.001` 还原原始 ZIP

前提：

1. **所有分卷（`.001` 到 `.011`）必须放在同一个目录中**，保持原文件名且编号连续，不要改名或只复制部分分卷。
2. 先按上一节校验全部分卷。
3. 预留足够磁盘空间（至少容纳还原出的约 410 MiB 原始 ZIP，以及后续完整解压目录）。下文命令在还原目录的上一级执行，例如当前目录就是 `parts/`，还原结果写到 `.\restored\`。

在 Windows PowerShell 中执行：

```powershell
$SevenZip = 'C:\Program Files\7-Zip\7z.exe'
# 若 7z.exe 已加入 PATH，可改用：$SevenZip = '7z'
& $SevenZip x -tsplit .\DistInfer-Standalone-Windows-x64.zip.001 -o.\restored -y
if ($LASTEXITCODE -ne 0) { throw "7-Zip 还原失败，退出码：$LASTEXITCODE" }
```

说明：

- `-tsplit` 很关键：它明确让 7-Zip 按 `Split`（原始字节分卷拼接）格式处理 `.001` 分卷序列，输出成员 `DistInfer-Standalone-Windows-x64.zip` 本身，而不是把内容当作 ZIP 包直接解包。
- 7-Zip 会自动找到同目录下的 `.002` 到 `.011`。已在 7-Zip 26.03 实测：识别 `Type = Split`、`Volumes = 11`、`Total Physical Size = 430315806`，还原文件名恰为 `DistInfer-Standalone-Windows-x64.zip`。
- 如果用 7-Zip 图形界面，也可将全部分卷放在同一目录后，右键 `.001` 选择“7-Zip”→“合并文件...”（Combine files）合并为 `DistInfer-Standalone-Windows-x64.zip`；命令行方式以上述 `7z x -tsplit` 为准。

### 还原后必须复核整体 hash

在 PowerShell 中执行：

```powershell
$restoredZip = '.\restored\DistInfer-Standalone-Windows-x64.zip'
$actual = (Get-FileHash -LiteralPath $restoredZip -Algorithm SHA256).Hash.ToLowerInvariant()
$expected = '6b03ec02424ae80529bfd80ca73919dcaa17fd6dbb7cf826fea268e1e6f223a7'
Write-Host "实测 SHA256: $actual"
if ($actual -ne $expected) { throw '还原后的 ZIP SHA256 不匹配，请勿使用！' }
Write-Host '整体 SHA256 校验通过'
```

也可执行 `certutil -hashfile .\restored\DistInfer-Standalone-Windows-x64.zip SHA256` 查看摘要并与上面的预期值逐字符比对。整体 hash 不一致时不要解压或启动，应重新核对分卷来源与完整性。

## 4. 指南依据与整体解压部署

以下部署、启动、验证、停止与故障说明严格依据只读指南 `../../dist/guides/v0.1.0/DistInfer-Standalone-Windows-x64/README.md`（版本 `0.1.0`），不添加指南外的启动参数或脚本。

本包定位与边界（来自指南）：

- 用于单机离线课堂演示和本地 Agent Web，不含 ECS 证书，不申请加入算力池。
- **不含 ShoppingMark 商城本体**、商城数据库/账号或业务数据。课堂观察是固定的合成脱敏事件，不会请求真实商城。会话数据库首次运行后在包外创建，不随包提供。

部署步骤：

1. 指南要求核对同版本目录的 `SHA256SUMS` 与 `manifest.json`（平台 `windows/amd64`、大小和 SHA-256）。本次分卷任务已核对工作根目录 `SHA256SUMS` 中的本 ZIP 条目并验证整体 SHA-256；`manifest.json` 不在本次授权读取范围内，未在此核验。在完整发行目录部署时，请按指南补齐 `manifest.json` 核对。
2. 将还原且整体 SHA-256 校验通过的 ZIP 用 `Expand-Archive` **整体解压**到当前用户可写的新目录（不要覆盖已有目录）：

   ```powershell
   Expand-Archive -Path '.\restored\DistInfer-Standalone-Windows-x64.zip' -DestinationPath 'D:\DistInfer-Standalone-Demo'
   Set-Location 'D:\DistInfer-Standalone-Demo\DistInfer-Standalone-Windows-x64'
   ```

   路径 `D:\DistInfer-Standalone-Demo` 只是示例目标位置，可改成当前用户可写的新目录；进入子目录名应为包内唯一的同名顶层目录 `DistInfer-Standalone-Windows-x64`。

3. 按指南确认 `VERSION` 为 `0.1.0`、只有一个同名顶层目录，且不存在 `ecs.crt`：

   ```powershell
   Get-Content -LiteralPath .\VERSION    # 应为 0.1.0
   Test-Path -LiteralPath .\ecs.crt      # 应为 False
   Get-ChildItem -LiteralPath 'D:\DistInfer-Standalone-Demo' -Directory
   ```

4. 包内布局：

   ```text
   DistInfer-Standalone-Windows-x64/
   ├── VERSION
   ├── README.md
   ├── agent.exe               # 与 Client 包同一二进制，内嵌 Web
   ├── chat.py / testy.py / classroom.py
   ├── skills/shopping-api-diagnostics/SKILL.md
   └── engine/                 # 与 Provider 完全相同的 34 个文件
   ```

   `engine/` 含完整 DLL、`llama-server.exe`、`qwen.gguf` 和许可。**保持整体，不要只复制 EXE 或混用其他 DLL。**

## 5. 启动前准备

- Windows x64，建议至少 4 GB 可用内存；模型使用 CPU，不需要 GPU、Go、Node.js 或联网下载。
- **Python 3.10 及以上（64 位 CPython）**，三个 Python 文件仅用标准库，无需 pip。
- Windows 无 `python3` 命令时，按指南可用等价的 `python` 或 `py -3`，先检查 `--version`（确认版本 ≥ 3.10 且为 64 位）。下文指南命令写的是 `python3`，若你的环境用 `python` 或 `py -3`，按指南将命令开头的 `python3` 替换为对应命令即可，其余参数不变：

  ```powershell
  python3 --version
  # 或：python --version
  # 或：py -3 --version
  ```

- 若引擎提示缺少 MSVC 运行库，通过可信软件分发安装 Microsoft Visual C++ 2015–2022 x64 Redistributable。
- 后续所有启动命令都先 `Set-Location` 进入上述包根目录（即包含 `classroom.py`、`agent.exe` 和 `engine/` 的目录）执行。

## 6. 启动一：离线自动课堂示例（推荐课堂演示）

进入包根目录后直接执行：

```powershell
python3 -B classroom.py
```

（无 `python3` 时按第 5 节替换为 `python -B classroom.py` 或 `py -3 -B classroom.py`。）

指南描述的自动流程：

- 自动选择两个不同的回环空闲端口，先启动本地 `llama-server`（模型 `testy`、上下文 4096、单并发、CPU），等待 `/health`；再启动 `agent.exe` 并等待 `/ui/`。
- 随后执行固定合成观察 `PUT /api/cart/{id}`（HTTP 200、`businessFailure=True`），进入中文多轮追问。
- 输入 `q`、`quit`、`exit` 或空行结束；启动器自动回收 Agent 和引擎。
- 自动模式的本地 Bearer 每次随机生成，不会打印或传给引擎，子进程会清理继承的敏感变量。该模式以终端交互为主；需要手动控制 Web 时看下一节。
- 正常离线流程不需要 ECS、客户端上游令牌或互联网。

非交互单次复测（在包根目录执行）：

```powershell
python3 -B classroom.py --question '刚才的业务成功了吗？'
```

默认数据目录为 `%USERPROFILE%\.dist-infer\classroom`。多人共用机位时，应使用不同 Windows 用户，或显式指定彼此隔离且可写的目录（以下路径为指南示例）：

```powershell
python3 -B classroom.py --data-dir D:\ClassroomData\student01
```

## 7. 启动二：手动 Agent Web

在**窗口 A** 进入包根目录并启动引擎：

```powershell
.\engine\llama-server.exe -m .\engine\qwen.gguf --alias testy `
  --host 127.0.0.1 --port 15002 -c 4096 -np 1 -ngl 0 -n 128
Invoke-RestMethod -Uri http://127.0.0.1:15002/health
```

（PowerShell 中第一行末尾的反引号 `` ` `` 是换行续行符，反引号后不要有空格；也可把该命令合并为一行执行。）

健康检查成功后，在**窗口 B** 进入同一包根目录并执行（与指南一致）：

```powershell
$env:AGENT_ADDR = '127.0.0.1:18080'
$env:AGENT_DB = Join-Path $env:LOCALAPPDATA 'DistInfer\standalone\agent.db'
New-Item -ItemType Directory -Force -Path (Split-Path $env:AGENT_DB) | Out-Null
$env:AGENT_SCOPE = 'testy'
$env:AGENT_MODEL = 'testy'
$env:AGENT_UPSTREAM = 'http://127.0.0.1:15002'
$env:AGENT_PRINCIPAL = 'local'
$env:AGENT_SKILLS = Join-Path (Get-Location) 'skills'
$secret = Read-Host '设置本地 Agent 令牌（至少24个随机字符）' -AsSecureString
$ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secret)
try { $env:AGENT_TOKEN = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr) }
finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr) }
.\agent.exe
```

使用方式：

- 打开 `http://127.0.0.1:18080/ui/`，输入刚设置的令牌（**不加 `Bearer `**），模型填 `testy`。
- 同一网页会话可连续追问；新主题请新建会话。
- `AGENT_SKILLS` 必须指向 `skills` 父目录（上面的命令以包根目录下的 `skills` 设置），可按需省略。
- Agent 日志显示 `/ui/` 且浏览器能打开，说明内嵌 Web 正常；实际回复还依赖引擎健康。

## 8. 验证与命令行多轮

窗口 B 另有 Agent 运行时，可在**窗口 C** 设置相同令牌后执行（以下完全采用指南命令，先把 `<包目录>` 替换为实际包根目录）：

```powershell
Set-Location '<包目录>'
$env:AGENT_URL = 'http://127.0.0.1:18080'
$env:AGENT_MODEL = 'testy'
$created = python3 -B chat.py create '离线多轮测试' | ConvertFrom-Json
$id = $created.id
python3 -B chat.py send $id '请记住代号青松' --key 'turn-001'
python3 -B chat.py send $id '代号是什么？' --key 'turn-002'
python3 -B chat.py view $id
```

（指南说明窗口 C 还需“设置相同令牌”，即在与窗口 B 相同的 `$env:AGENT_TOKEN` 值下执行；上面代码块本身保留指南原样，不代为生成或硬编码令牌。）

- 相同会话 ID 保留多轮上下文。每轮使用新幂等键（上面示例分别为 `turn-001`、`turn-002`）；结果不明时只用原键重试同一轮原文。
- `testy.py` 是 Python 库，可用 `Testy.observe()` 和同会话 `followup()`，**不是独立 CLI**。

## 9. 停止、故障与安全边界

停止：

- 自动课堂模式退出时自动清理子进程（输入 `q`、`quit`、`exit` 或空行）。
- 手动模式分别在 Agent、引擎窗口按 `Ctrl+C`；**关闭浏览器不会停止服务**。
- 结束后清除当前 shell 不再需要的令牌变量；包外数据库保留或删除由数据所有者决定。

故障排查（按指南）：

- **找不到引擎/模型**：确认从完整包根目录运行，或向 `classroom.py` 显式传 `--engine`、`--model-file`。
- **引擎健康检查超时/进程退出**：检查 DLL、VC++ 运行库、模型完整性、内存和端口占用；首次加载可能较慢。
- **Agent 启动失败**：检查 `AGENT_DB` 父目录、回环地址、scope 和令牌配置。
- **401**：核对本地 `AGENT_TOKEN`；**502**：检查引擎健康、模型别名和 `AGENT_UPSTREAM`。
- **网页有回复但内容异常**：演示规则会标记离线回退/事实纠正；模型补充解释仍须结合接口规范核实。

升级（按指南）：停止所有进程后冷备份包外数据目录，整体替换程序目录并重新核对摘要；不要在运行中覆盖引擎或复制旧数据库进包，回滚同样先停机；引擎升级必须完整同步 DLL、模型和许可，不能只换一个文件。

安全边界（按指南）：

- 默认仅绑定 `127.0.0.1`，不要端口映射、开放防火墙入站或改为公网监听。
- 网页静态资源可回环读取，但 Conversation API 仍需 Bearer。
- 模型与 Agent 能读取会话内容，SQLite 也会保存历史，只使用非敏感教学数据并保护用户目录。商城鉴权、页面和业务数据不在本包边界内。
- 不要上传令牌、Cookie、原始业务响应、数据库或日志到报告。
