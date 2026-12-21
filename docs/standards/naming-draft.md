# #45 命名与回调约定增补草案

状态：供审查的小范围增补，不是全仓改名计划。本文基于主线 `5163bd1` 的既有贡献与注释指南，只补充 #45 要求的命名、锁所有权和回调约定；合入时应拆入对应语言指南，不替换原有内容。

## 适用范围

- “现行”表示已有代码和规范共同支持的规则；“提议”仍需单独批准。
- 只约束新写或本次触及的内部名称。JSON、HTTP、SQLite、外部错误码、Android 框架回调和 Native ABI 保持原样。
- 不机械重命名既有公开 API，不为了统一形式引入新枚举、前缀或全仓 lint。
- 时间、字节数等单位保留在名称或类型中，例如 `refreshIntervalMs`、`last_initialization_seconds_`。

## 拟并入 Go 指南：命名、锁与回调

### 首字母缩写与接收者

- 按 Go 可见性确定大小写，内部新代码统一使用 `ID`、`HTTP`、`URL`、`API`、`JSON`：如 `requestID`、`instanceID`、`baseURL`、`managedHTTP`，导出时使用 `ID`。
- 不为统一拼写直接改动持久化结构、JSON 键或既有外部 Go API；例如 Manager 的既有存储字段需要单独的兼容性审查。
- 接收者使用短而一致的名称，不用 `this` 或 `self`。`DispatchState` 使用 `d`，`Manager` 使用 `m`，`nodes` 使用 `n`；同一类型的方法保持同一接收者名。

### 有限状态与常量

- 有限内部状态优先使用具名类型和具名常量，例如 `dispatchResult` 及 `dispatchReserved`、`dispatchCanceled`，不要用松散整数或无说明的布尔模式参数区分分支。
- 零值应是安全、明确的状态，或确保零值不可在业务流程中出现。
- 外部错误码和协议字符串仍是兼容边界；内部具名类型不改变它们的线上表示。

### 锁所有权

- 在拥有锁的类型旁集中说明锁保护的字段、原子操作顺序，以及哪些操作绝不能持锁执行。`DispatchState.mu` 保护准入、预留、释放和健康状态；后端网络调用在锁外执行。
- `...Locked` 后缀表示调用者已经持有对应锁，被调函数不得重复加锁。普通入口自行加锁并尽量缩小临界区。
- 资源释放、历史事件记录和下一次派发的顺序若构成不变量，应在操作旁说明，而不是让读者从多个调用点拼接。

### 回调与谓词

- `slices.DeleteFunc` 等场景中的短纯谓词可以内联，只保留一个清晰表达式。
- 包含副作用、等待、清理、状态迁移或错误处理的回调展开成多行；只有复用或领域含义明确时才提取具名函数。
- 回调参数使用领域名称，如 `instance`、`entry`、`job`。避免用一个布尔参数切换多个操作模式，优先使用描述性入口或结果类型。
- 异步回调必须说明捕获对象、进程或通道由谁拥有，以及完成通知由谁关闭；每个子进程仍只有一个 `Wait` 调用者。

## Native：现行 C++ 规则与前缀提议

### 现行规则

Native 继续使用 Google C++17 与 RAII：非静态类数据成员使用尾随下划线，结构体字段不加；常量和枚举值使用 `k` 前缀；成员函数使用 `Start()` 形式。当前 `WirelessRecovery` 与 `WiredRecovery` 都使用 `last_initialization_seconds_`，完整保留了时间单位。

### 窄窗口可见性提议（未批准）

| 候选名 | 优点 | 代价与结论 |
| --- | --- | --- |
| `last_initialization_seconds_` | 符合现行规则，词语和秒单位完整 | 窄窗口可能遮住尾随下划线；默认保留 |
| `m_last_init_seconds` | 成员前缀在左侧可见，保留秒单位 | 引入 `init` 缩写和全仓迁移成本；不建议采用该缩写 |

若以后单独批准 `m_` 方案，优先比较完整写法 `m_last_initialization_seconds`，不要同时使用 `m_` 与尾随下划线。`m_` 只考虑非静态类数据成员；成员函数继续 `Start()`，结构体、常量、枚举和 ABI 保持原规则。本草案不授权任何前缀迁移。

## 其他语言命名提议（均不授权机械迁移）

### Vue 与 TypeScript

- 类型、接口和组件使用 `PascalCase`；变量、函数和类字段使用 `camelCase`。类字段不加 `m_`，需要显式成员访问时使用 `this.lastInitializationMs`；Vue `setup` 中的 `ref` 继续通过 `.value` 访问。
- 保留组件级常量的现有 `camelCase` 风格，如 `hardwareFields`，不因 `const` 声明就改为全大写。优先沿用字符串联合等现有建模方式；确需 `enum` 时，类型和成员使用 `PascalCase`。
- 短纯转换可内联箭头函数；带请求、状态迁移或清理的回调展开或使用具名函数。说明 `AbortController`、定时器和组件卸载分别取消什么，不把 `Promise.race` 当成取消。
- HTTP 的 `snake_case` 字段只在解析边界转换，不修改协议。

### Android Java

- 将当前代码风格明确为：类使用 `PascalCase`，方法、字段和局部变量使用 `camelCase`，`static final` 常量与枚举值使用 `UPPER_SNAKE_CASE`。
- 非静态字段不使用 `m_` 或 `s_`；需要区分字段时使用 `this.worker`。Android 生命周期方法、监听器和外部 JSON 键保持框架或协议规定的大小写。
- 短纯监听器可使用 lambda；跨线程、带多项副作用或需要资源清理的 lambda 展开，并注明 UI 线程、worker 和 Activity 生命周期的归属。

### Python

- 遵循 PEP 8：函数、字段和局部变量使用 `snake_case`，类使用 `CapWords`，真正的模块级共享常量和枚举成员使用 `UPPER_SNAKE_CASE`。
- 实例成员通过 `self` 访问，类成员通过 `cls` 访问，不加 `m_`。`root`、`web`、`out` 这类可重新绑定或路径计算变量不因位于模块作用域就冒充常量。
- `lambda` 只用于短纯表达式；带 I/O、异常处理或资源清理时使用具名 `def`。外部命令参数和 JSON 键不在改名范围内。

### PowerShell

- 公开命令沿用经批准的 `Verb-Noun`，参数使用 `$PascalCase`，局部变量使用 `$camelCase`；脚本级只读常量和自定义枚举成员使用 `PascalCase`，自动变量保持系统名称。
- 类属性不加 `m_`，类方法内使用 `$this.Property`。不要为普通脚本变量添加成员前缀。
- 短纯管道脚本块可以内联；带外部进程、设备副作用或清理的脚本块展开，明确 `$LASTEXITCODE`、临时目录和句柄由谁处理。

## 审查与验证入口

- 对照本次 Go 差异检查 `requestID`、`byID`、`managedHTTP`、`dispatchResult`、`...Locked` 和多行回调示例，确认指南描述的是实际代码。
- 对照 `wireless_recovery.hpp` 与 `wired_recovery.hpp` 核对 Native 现行字段规则；本草案不要求修改这两处实现。
- 文档链接在合入前逐一检查，相对链接必须指向目标分支已有文件。代码行为验证仍使用各模块既有公开测试，不用文本检查代替行为测试。

## 官方参考

- [Go Code Review Comments：initialisms 与 receiver names](https://go.dev/wiki/CodeReviewComments#initialisms)
- [Go 语言规范：常量](https://go.dev/ref/spec#Constants)
- [Google C++ Style Guide：变量命名](https://google.github.io/styleguide/cppguide.html#Variable_Names)
- [Google Java Style Guide：命名](https://google.github.io/styleguide/javaguide.html#s5-naming)
- [PEP 8：命名约定](https://peps.python.org/pep-0008/#naming-conventions)
- [PowerShell：批准的命令动词](https://learn.microsoft.com/en-us/powershell/scripting/developer/cmdlet/approved-verbs-for-windows-powershell-commands?view=powershell-7.5)
