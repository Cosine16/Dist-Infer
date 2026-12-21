# AI 辅助编程 · Dist-infer 现场手册

从 [第一页](index.html#/0) 开始。方向键翻页，F 全屏，Esc 总览。双击 HTML 即可离线播放。演讲者备注使用本地 HTTP 服务打开后按 S。Reveal.js 5.2.1 及其 [许可](vendor/LICENSE) 已随附。

## 开场 30 秒

我在软件测试课做商城接口测试。商城有个助手叫 Testy，能根据接口结果给出测试建议。如果没有收到点评，怎么知道是模型没启动、请求还在等待，还是模型已经答了但建议不可靠？我的项目 Dist-infer 管理模型服务，分配推理请求，还能在派发前暂停请求并追踪结果。今天用一条购物车用例现场验证。

## 课前预检

本机 PowerShell 7，以下从 dist-infer 仓库根目录执行。当前已构建本地调试版。若需重建，使用相邻 dist-infer-integration 工作树的 30fe5d1 版本。当前展示文稿所在分支和 Windows 启动器内置版本不能假定带有调试面板。

```powershell
Push-Location ../dist-infer-integration
try {
  go build -o ../dist-infer/.cache/class-scheduler.exe ./cluster-ctl/scheduler/cmd/scheduler
} finally { Pop-Location }
```

演示依赖本机已有的 .cache/dual-machine/node-local/bin/llama-server/llama-server.exe 和 .cache/dual-machine/node-local/models/ms.gguf。模型、可执行文件和测试框架不随幻灯片分发。可用 -Server、-Model 和 -Scheduler 指定绝对路径。自动彩排需要 Chrome、Node 和 playwright-core，手动演示无需 Node。

```powershell
./docs/presentation/rehearsal.ps1 -Verify
```

看到 PASS 后等待命令退出。它实际启动本机模型和调度器，在 Chrome 中拦截请求，执行 case.ps1，放行，检查终端输出与网页 ID 匹配并查询完成记录。只验证单次本机流程。测试结束自动关闭本次启动的服务。手动演示前重新运行下方命令。

## 现场双窗口操作

1. 投屏前，终端 A 运行下方命令，保留该窗口。仅绑定本机，19280 是调度器，19281 是模型。端口冲突则先确认占用来源，勿停无关进程。

```powershell
./docs/presentation/rehearsal.ps1
```

2. 在浏览器打开 http://127.0.0.1:19280/ 。确认可用后端 1/1，点调度调试，复制 A 的一次性口令并连接。清空剪贴板，回 A 按一次回车清屏，最小化 A。不要投屏终端 A 或刷新已连接的浏览器。只分享演示窗口。
3. 终端 B 先执行一次下方命令预热，核对回答与 ID。正式展示第 10 页时切回已连接的标签页。选开启调试、chat、拦截下一条。再到 B 执行同一命令。

```powershell
./docs/presentation/case.ps1
```

4. 回网页指给老师看调试等待 1、执行中 0。请老师决定何时放行，限 60 秒。放行后在 B 读 ID 和回答。网页关闭面板，进入请求追踪，点击相同 ID，区分人工等待和模型执行时间。再次直接运行 B 作为对照。
5. 第 12 页展示彩排反例。即便现场回答正确，也可以用反例说明人工判断的重要性。第 13 页由老师指定一个账户条件，说明业务断言。演示结束在 A 回车，退出本次启动的进程。

## 周三核对表

| 验证项 | 通过条件 | 当前证据 |
| --- | --- | --- |
| 本机真实推理 | 放行后 ID 一致，有正文且追踪显示完成 | 本机 Chrome 自动彩排通过 |
| AI 建议质量 | 与购物车权限规则一致 | 曾出现反例，需要人工复核 |
| Testy 原应用 | 在商城中触发真实操作，检查点评来源和降级状态 | 本演示没有启动商城 |
| Testy 经 Dist-infer | 同一次商城操作可关联到调度追踪，最终来源为 model | 未接通，需解决流式协议和调用字段差异 |
| 两台主机 | 同配置、单槽、独占，串行六次各三次，并发六次捕获两执行四等待，记录超时与恢复 | 本轮未验，不据此承诺稳定性 |

Testy 的 Llama.java 调用 client.stream。调度器只接收非流式 JSON，连 stream=false 也会拒绝。只改端口无法完成适配。软件测试课若验收商城功能，应另用原环境检查未登录与登录对照、实际点评来源、失败降级。脚本重放只能证明调度路径。

## 版本及故障处理

- 第 5 页依据 Windows 启动器 0.2.0 的运行概览绘制。第 6、7、11 页是独立调试构建的实测截图。GitHub 截图可在第 9 页切出展示。
- 400 先检查请求字段。没有命中时核对 19280 端口、chat 名称和一次性规则。超时须重新设置规则。0/1 先确认模型加载，切勿把网页打开当成推理成功。
- 模型或浏览器故障时展示保留的截图，并在记录中标注现场未通过。网络不稳时不切换到双机。调试口令仅用于本次进程，不写入投影片。
- demo.ps1 的 serial、concurrent 仅适用于支持动态双节点的另一个版本，详见 [双机测试](../../cluster-ctl/scheduler/README.md)。single、pair 会各发 60 次请求。课堂只使用 case.ps1。
