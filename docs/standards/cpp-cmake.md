# C++ 与 CMake 注释约定

适用于 Native 的 C++17 源码、主机测试以及 CMake 构建。项目已有 Doxygen 风格，不需要另造注释格式。

## C++ 声明处

头文件首先服务调用者。根据接口实际包含的信息选用 `@brief`、`@param`、`@return`、`@note`，不为空凑标签。

一个完整声明注释应回答适用的问题：

- 这个对象或操作代表什么，调用前置条件是什么？
- 时间、字节数、返回码和字符串编码的单位或格式是什么？
- 空字符串、`false`、负值和异常分别表示什么？
- 调用后谁拥有指针、引用、FD、子进程或网络资源？
- 引用和指针必须存活到什么时候，是否允许修改传入对象？
- 是否只允许主循环单线程调用，是否可重入？
- 失败是关闭式处理、留待下一轮重试，还是需要调用者清理？

`@brief` 保持一句话。跨模块安全规则可以在声明处概括，再链接维护者指南，不要在多个头文件中写不同版本的长篇规则。

## C++ 实现处

实现注释只解释局部代码无法表达的内容：

- 状态转换和计时器为什么在某条边沿初始化或复位。
- 破坏性系统操作前为什么必须重新观察或复查。
- 为什么失败要保留现场、延迟清理或进入下一轮。
- 位运算、字节序、地址池边界等算法的非显然前提。
- 命令输出、秘密信息、路径和权限为什么必须特殊处理。

不要解释每个 `return`、RAII 析构、标准容器操作或条件语句的字面含义。算法需要长篇教学时，在维护者指南中建立学习条目并链接一手资料。

## 仓库内正例

- `MonotonicClock`：说明单调时钟用于避免墙上时间调整破坏超时。
- `ChildProcess::ReplaceWith`：明确替换失败时新旧子进程的所有权。
- `WiredRecovery::StartEthernet`：解释 Android 在有线链路拉起时拥有 DHCP，不能启动第二个客户端。
- SSH 观察：说明无法分类的连接保持 `unknown`，以及为什么握手和 tunnel 也计入安全观察。
- 无线资源恢复：说明只处理同一次启动建立的资源记录。
- 热点启动：明确口令不得复制到日志。

这些例子的价值在于契约和原因，而不是使用了多少 Doxygen 标签。

## 不应添加的注释

- “设置变量”“返回结果”“检查是否为空”等同义复述。
- 对简单 getter、明显资源释放或标准库调用的逐行旁白。
- 把测试中的每个断言再翻译一遍。
- 把未来多后端、自动恢复或其他规划写成当前行为。

## CMake

只注释读者无法从目标名直接看出的内容：

- 为什么拆分目标，哪些依赖是有意公开的。
- 主机与 Android 源码边界，为什么某些平台文件不进入主机测试。
- 编译选项和测试只在特定平台启用的原因。
- 生成文件、编译数据库或外部工具链的副作用。

不逐行解释 `add_library`、`target_sources` 等标准命令。构建文档记录可执行命令，CMake 注释记录构建图的非显然原因。

## 格式化与验证

`.clang-format` 中的 Google 基线是排版规范，不代表注释内容质量。改动 C++ 时在工具链可用的情况下运行 clang-format 检查，并至少执行相关 CTest。主机测试不能代替 Android 交叉构建或实板验证。

## 权威参考

- [Doxygen: Documenting the code](https://www.doxygen.nl/manual/docblocks.html)：本项目现有块与标签语法；Doxygen 不是 ISO C++ 注释标准。
- [C++ Core Guidelines: Resource management](https://isocpp.github.io/CppCoreGuidelines/CppCoreGuidelines#Rr-raii)：RAII 与资源句柄原则。
- [clang-format](https://clang.llvm.org/docs/ClangFormat.html)：排版与 dry-run 检查。
- [CMake language](https://cmake.org/cmake/help/v3.22/manual/cmake-language.7.html)：与当前 Android 工具链相符的语言手册入口。
- [CTest](https://cmake.org/cmake/help/v3.22/manual/ctest.1.html)：测试运行与失败输出。
