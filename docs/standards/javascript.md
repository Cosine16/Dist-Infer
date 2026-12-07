# 浏览器 JavaScript、HTML 与 CSS 注释约定

适用于 cluster scheduler 内嵌的原生 ES module 和页面。当前没有 npm、打包器或独立前端服务，本规范不引入这些依赖。

## JavaScript

普通局部变量、DOM 赋值和 Promise 调用不需要旁白。导出的监视入口使用 JSDoc，至少说明：

- 必需的根元素与 `data-*` 属性，以及页面提供这些值的责任。
- 可注入的 fetch、时钟和定时器边界；生产默认值与测试替身必须具有相同行为。
- 返回的初始完成 Promise、刷新、过期检查和停止操作分别代表什么。
- 停止是否中止进行中的请求，调用后是否还可能渲染。

复杂状态语义集中写一次，不要在每个渲染函数重复：

- 状态触发条件与优先级，尤其是监视失败和快照过期的关系。
- 浏览器本地接收时间用于新鲜度，服务端观测时间用于展示最后成功快照。
- 防重叠请求、超时、中止和后续恢复的不变量。
- 快照中的服务 `ready` 与控制器首次刷新 Promise 的区别。

`Promise.race` 只采用首先 settle 的结果，不会自动取消落后的工作。需要取消时必须同时解释或实现 `AbortController`，不能把“竞速返回”写成“底层请求已经停止”。

## HTML

HTML 注释只解释非显然的结构契约，例如脚本依赖哪些 `data-*` 属性、哪些区域承担可访问性通知。不要给每个字段、脚本标签或语义明确的元素加注释。

用户可见文本保持中文；代码、字段名与新增 JSDoc 保持英文。动态文本使用安全的文本赋值，不以注释代替输入校验或转义。

## CSS

CSS 通常不需要注释。只有视觉状态与语义状态的对应关系、无样式回退或特殊可访问性处理不显然时才说明。不要解释颜色值、flex/grid 或媒体查询的语法。

## 验证

- 使用 Node 内置测试运行器，通过公开监视入口和可控 fetch、时钟、定时器验证行为。
- 至少覆盖正常刷新、过期、失败、挂起超时和恢复；新增状态优先级时添加对应公开行为测试。
- 不用 DOM 内部快照或私有函数测试代替用户可观察状态。
- 当前没有真实浏览器 E2E；未执行时明确记录，不把 Node 替身测试写成真实浏览器验收。

## 参考资料

- [JSDoc: Getting Started](https://jsdoc.app/about-getting-started)：文档块和标签的基本用法。
- [MDN: HTML comments](https://developer.mozilla.org/en-US/docs/Web/HTML/Guides/Comments)：HTML 注释语法与限制。
- [MDN: CSS comments](https://developer.mozilla.org/en-US/docs/Web/CSS/Guides/Syntax/Comments)：CSS 注释语法。
- [MDN: AbortController](https://developer.mozilla.org/en-US/docs/Web/API/AbortController)：通过信号取消异步操作。
- [MDN: Promise.race](https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/Promise/race)：竞速语义及其不取消落后 Promise 的限制。
- [Node.js Test Runner](https://nodejs.org/api/test.html)：当前无第三方依赖的浏览器逻辑测试入口。
