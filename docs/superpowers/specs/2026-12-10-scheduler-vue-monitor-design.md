# 服务调度监视器：Vue 3 与 TypeScript 迁移设计

状态：已批准。2026-12-10。

## 目标与背景

从完整调度后端提交 `7ae7396` 新建 `feat/scheduler-vue-monitor`。该基点已有静态多后端、模型映射、健康检查、共享并发容量、每模型有界 FIFO 队列、结构化日志和优雅关闭。本次保留这些 Go 行为与 HTTP JSON 合同，将原生 HTML/JavaScript 监视器迁移为 Vue 3 + TypeScript。

运维人员打开 `http://127.0.0.1:8080/` 后，可以快速区分调度器进程状态与各推理后端的可用状态。页面周期刷新，在失败、超时、过期和恢复时不会把旧快照伪装成最新状态。

## 范围

- 展示现有状态 API 已提供的调度器实例、存活/请求接入、公开模型、后端实例可用性、观测时间和最后成功快照。
- 增加后端可用数量摘要及“立即刷新”。
- 生产环境仍由同一个 Go 进程同源托管，不引入独立生产前端服务、Vue Router、Pinia、WebSocket 或数据库。
- 不实现节点心跳/能力清单、请求运行指标、亚毫秒刷新修复、远程控制、认证/TLS 或实时推送。

## 方案与取舍

采用“Vite 构建 Vue SPA，Go `embed.FS` 托管构建产物”。相比独立前端生产服务，它保留现有单二进制部署和同源 API；相比继续维护原生 DOM 模块，它满足 Vue 3/TypeScript 要求并提供组件化展示和类型检查。

前端源码与 lockfile 入版本控制，构建后的 `web/dist` 也提交，使干净检出仍可只凭 Go 工具链测试和运行。代价是前端变更需同步生成并审查小型构建产物。

## 页面与状态

中文、响应式深色运维面板：顶部为标题、调度器状态徽章和立即刷新按钮；摘要卡展示进程存活、请求接入、公开模型数、可用后端数/总数；详情区列出公开模型和各后端实例的“可用/不可用”；底部显示服务端观测时间、浏览器最后一次成功接收信息和自动刷新说明。状态不只靠颜色表达，失败提示使用可访问性通知区域。

状态优先级沿用当前公开行为：

- 成功且 `alive && ready` 为 `healthy/正常`。
- 成功但任一为 false 为 `unhealthy/未就绪`。
- 最后成功快照超过三个刷新周期且之后没有失败为 `stale/状态过期`。
- HTTP 错误、网络错误、非法 JSON/快照或超时为 `unknown/监视中断 / 未知`，且失败优先于过期。

失败后保留并明确标注最后成功快照；后续成功刷新恢复。后端 `available` 仅独立展示，不改变调度器整体 `healthy/unhealthy` 的含义。

## 前端边界

前端位于 `cluster/scheduler/internal/scheduler/web/`：

- `package.json` 与 `package-lock.json`：Vue 3；开发依赖使用 Vite、TypeScript、vue-tsc、Vitest、Vue Test Utils 和 jsdom，脚本覆盖 dev/build/typecheck/test。
- `vite.config.ts`：Vue 插件、同源 `/assets/` 构建路径、仅开发使用的 `/api` 代理；开发服务器给刷新周期占位符提供默认值，生产占位符仍由 Go 注入。
- `index.html` 与 `src/main.ts`：应用入口，从根元素读取 Go 注入的 `data-refresh-interval-ms`。
- `src/types.ts`：状态 API、后端实例与展示状态类型。
- `src/monitor.ts`：带类型运行时校验的 fetch、刷新控制器、注入式 fetch/时钟/定时器、防重叠、超时 abort、过期检查、停止生命周期。
- `src/App.vue` 与 `src/style.css`：以 Vue 响应式状态渲染面板，组件卸载时停止周期任务。

不增加运行时配置热更新。快照里的 `refresh_interval_ms` 仅用于 API 描述，实际周期继续取嵌入 HTML 的静态配置。

## Go 托管边界

- `monitor.go` 保留状态快照、后端脱敏、模型排序和只读约束；用 `embed.FS` 读取提交的 `web/dist/index.html` 与 `web/dist/assets/*`，保留 Go 对 HTML 刷新周期的模板注入。
- `handler.go` 保留 `/` 和 `/api/v1/monitor/status`，将 `/monitor.mjs` 替换为精确的 `/assets/` 静态资源路由。不使用 SPA catch-all 吞掉未知 API 的 JSON 404。
- 页面与资源仅接受无 query 的 GET；设置正确 Content-Type、`nosniff` 和缓存头。未知资源为 404，旧 `/monitor.mjs` 不再作为公开路由。
- 删除被替换的原生页面、脚本和 Node 测试，不改动推理、队列、健康检查或关闭实现。

## 测试接缝

1. **Go HTTP 公开接缝**：请求 `/`、`/assets/...`、`/api/v1/monitor/status` 和推理端点，验证状态码、正文、Content-Type、脱敏和路由约束；不测试 Go 私有函数来代替 HTTP 行为。
2. **监视控制器公开接缝**：通过 `src/monitor.ts` 导出的控制器及注入的 fetch/时钟/定时器观察公开响应式状态，覆盖刷新和生命周期；不直接修改内部变量。
3. **Vue 用户可观察接缝**：挂载 `App.vue`，通过文本、徽章、列表、按钮和 alert/status 区域断言渲染、旧快照保留及恢复；不用组件内部快照或私有方法代替用户行为。

控制器测试覆盖正常/周期刷新、过期保留旧值、失败保留旧值、失败优先于过期、超时 abort、恢复、防重叠、首次失败、非 2xx/非法快照和停止。Vue 测试覆盖后端状态展示、整体状态语义、无历史快照失败、恢复、立即刷新和卸载清理。

这些测试不等于真实模型、RK3566 网络或真实浏览器验收。交付前另以本机 headless 浏览器检查桌面和窄屏页面；真实后端与板端联调不在本次范围内。

## 构建与维护约束

- 前端变更后运行 `npm ci`、类型检查、Vitest 和生产构建，并提交同步后的 `dist`。
- Go 变更执行 gofmt、完整测试、go vet、本机构建与 Linux ARM64 交叉构建；race 仅在有可用 C 工具链时声明通过。
- 用户可见文本保持中文，源码注释使用英文；动态 API 数据使用 Vue 文本插值，不使用 `v-html`。
- 同步 Scheduler README、cluster 维护者导读和浏览器编码规范，不将构建成功描述为实板验收。
