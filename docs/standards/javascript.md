# 浏览器 TypeScript、Vue、HTML 与 CSS 注释约定

适用于 cluster scheduler 内嵌的 Vue 3 + TypeScript 监视器。源码、npm lockfile、Vite 构建产物和 Vitest 测试位于 `cluster-ctl/scheduler/internal/cluster/transport/web/`；生产仍由 Go 单进程托管，不引入独立前端服务。

## TypeScript 与 Vue

普通局部变量、响应式赋值和 Promise 调用不需要旁白。导出的监视控制器使用英文 TSDoc，至少说明：

- 调用者提供的刷新周期，以及 Go 页面注入该值的责任。
- 可注入的 fetch、时钟和定时器边界；生产默认值与测试替身必须具有相同行为。
- 返回的初始完成 Promise、刷新、过期检查和停止操作分别代表什么。
- 停止是否中止进行中的请求，调用后是否还可能渲染。

复杂状态语义集中写一次，不要在多个 computed 或组件中重复：

- 状态触发条件与优先级，尤其是监视失败和快照过期的关系。
- 浏览器本地接收时间用于新鲜度，服务端观测时间用于展示最后成功快照。
- 防重叠请求、超时、中止和后续恢复的不变量。
- 快照中的服务 `ready` 与控制器首次刷新 Promise 的区别。
- 后端实例 `available` 与调度器进程 `alive`、`ready` 是不同维度，前端不得自行合并成另一种健康语义。

`Promise.race` 只采用首先 settle 的结果，不会自动取消落后的工作。需要取消时必须同时解释或实现 `AbortController`，不能把“竞速返回”写成“底层请求已经停止”。

TypeScript 类型不代替不可信 HTTP JSON 的运行时校验。Vue 模板使用文本插值展示 API 数据，不使用 `v-html` 绕过转义；状态通知保留适当的 `role="status"`、`role="alert"` 和键盘可操作控件。

## HTML

HTML 注释只解释非显然的结构契约，例如 Go 模板需要保留的刷新周期占位符、开发服务器对该占位符的替代，以及可访问性通知区域。不要给每个字段、脚本标签或语义明确的元素加注释。

用户可见文本保持中文；代码、字段名与新增源码注释保持英文。生产 HTML 的刷新周期由 Go 静态配置注入，快照中的同名字段不是动态重配置通道。

## CSS

CSS 通常不需要注释。只有视觉状态与语义状态的对应关系、无样式回退或特殊可访问性处理不显然时才说明。不要解释颜色值、flex/grid 或媒体查询的语法。状态不能只靠颜色区分，窄屏布局不能隐藏关键失败信息。

## 构建与验证

- 使用 npm lockfile 固定依赖；前端变更后运行 `npm run typecheck`、`npm test` 和 `npm run build`，并同步提交 Go 嵌入的 `dist`。
- 使用 Vitest，通过公开监视控制器和可控 fetch、时钟、定时器验证行为；Vue Test Utils 与 jsdom 只断言用户可观察的组件行为。
- 至少覆盖正常刷新、过期、失败、挂起超时、恢复和生命周期；新增状态优先级时添加对应公开行为测试。
- 不用组件内部快照、私有函数或直接改写内部状态代替用户可观察测试。
- jsdom 不是真实浏览器 E2E；未执行真实浏览器检查时明确记录，不把 Node/jsdom 替身测试写成浏览器或实板验收。

## 参考资料

- [Vue 3 文档](https://vuejs.org/guide/introduction.html)：组件、响应式状态与模板的主要依据。
- [TypeScript 文档](https://www.typescriptlang.org/docs/)：静态类型与配置参考；运行时输入仍需校验。
- [Vitest 文档](https://vitest.dev/guide/)：前端控制器与组件测试入口。
- [MDN: AbortController](https://developer.mozilla.org/en-US/docs/Web/API/AbortController)：通过信号取消异步操作。
- [MDN: Promise.race](https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/Promise/race)：竞速语义及其不取消落后 Promise 的限制。
