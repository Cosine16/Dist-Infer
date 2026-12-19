# Native 维护者阅读指南

这份指南帮助你在不逐行通读全部实现的情况下定位 Native 的观察、决策、恢复和发布边界。它描述当前代码结构；算法学习主题集中在文末，接口字段以现有接口文档为准。

## 1. 先确认系统边界

Native 守护进程观察有线、无线、SSH 与配置状态，在既有策略下执行恢复并发布状态。它不是集群业务健康探针，也不替代 Android 系统网络服务。

- Android 在普通有线链路拉起时优先管理 DHCP；Native 只有在自身策略要求时才启动受管 DHCP 客户端。
- SSH 复用镜像已有服务、主机密钥和授权公钥。Native 观察监听与会话，并在允许时请求 init 恢复服务。
- Tailscale 控制面状态、Android `VALIDATED`、ICMP、TCP/22 和业务健康是不同证据，不能互相代替。
- 策略只消费恢复所需事实。上层业务故障不能悄悄混入无线健康并触发热点切换。
- 真实 STA/AP 并发、SELinux、驱动和镜像行为必须实板验证。

恢复优先级和会话保护先读 [现场 SSH 调试入口 ADR](../adr/0001-field-ssh-access.md)。

## 2. 模块地图

| 逻辑层 | 主要职责 | 阅读入口 |
| --- | --- | --- |
| 进程入口与平台 | 参数、Netlink 等待、主循环组装、Android/POSIX 操作 | `main.cpp`、`platform.cpp`、`lease_platform.cpp` |
| 策略与配置 | 严格配置解析、状态计时，只产生决策而不直接改系统 | `config.cpp`、`policy.hpp`、`policy.cpp` |
| DHCP 纯逻辑 | 地址、掩码、网关、DNS 校验和租约记录 | `lease_data.hpp`、`dhcp_hook.cpp` |
| 运行时基础 | 时钟、命令、存储、进程、FD、临时文件和路由分析 | `runtime.hpp`、`process.hpp`、`resources.hpp` |
| 恢复工作流 | 配置切换、有线/无线/SSH 恢复和状态发布 | `configuration_coordinator.*`、`wired_recovery.*`、`wireless_recovery.*`、`ssh_supervisor.*` |

源码位于 [Native src](../../node-serv/AIoT-rk3566/field-network/native/src/)。这里的 C++ 头文件是进程及测试内部接口；构建目标的 `PUBLIC` 链接和 include 可见性不代表稳定外部 SDK 或 ABI 承诺。

## 3. 阅读路径 A：一次主循环

从 [main.cpp](../../node-serv/AIoT-rk3566/field-network/native/src/main.cpp) 开始，沿一轮循环阅读：

1. 订阅链路、IPv4 和路由 Netlink 事件；无事件时也有有界等待。
2. 观察 SSH，再观察网络。
3. 应用期望配置。
4. 恢复 SSH，然后执行有线和无线恢复。
5. 格式化并原子发布状态。

注意状态文件主要反映本轮恢复动作之前的观察。刚请求启动的监听、地址或热点通常下一轮才进入快照。`--observe` 是单次主动采样，不证明常驻守护进程存活，也不恢复完整运行时状态机。

随后读 `NetworkObserver::Observe`，区分接口载波、地址、路由、SSH 监听、会话、Tailscale 和 Android 网络验证。`ready`、`mode=healthy` 或 `VALIDATED` 都不是全局业务健康。

## 4. 阅读路径 B：DHCP hook

沿以下问题阅读，而不是先追每个系统调用：

1. 哪个非选项参数进入内部 hook，root 与环境门如何阻止普通用户误用？
2. 输入如何验证地址、连续掩码、网关、DNS 和租约时间？
3. 哪些记录表示 offer、租约所有权、续约和失效？
4. 为什么外部已有地址不能仅因数值相同就被认领或删除？
5. 活跃或未知 SSH 会话出现时，哪些地址/路由操作必须延期？

纯数据校验与真实 Android 平台操作分开验证；前者主机测试通过不证明后者在镜像上正确。

## 5. 阅读路径 C：无线恢复与所有权

先读策略产生的目标状态，再读无线工作流：

1. STA、现场调试热点及当前镜像的互斥约束。
2. 自有记录中的启动标识、revision、pending、observed 和待清理含义。
3. 为什么只恢复同一次启动创建的资源，为什么不能删除外部资源。
4. 热点地址、DHCP、转发隔离和凭据读取的信任边界。
5. 每次破坏性操作前如何重新确认 SSH 会话安全门。

热点处于 AP 模式、客户端取得地址、SSH 可认证和业务可访问是不同验收层次，不能合并成一个布尔值。

## 6. 外部契约与文档

- [Native 接口说明](../../node-serv/AIoT-rk3566/field-network/INTERFACES.md)：CLI、配置/状态文件、权限、init、SELinux 与镜像依赖。
- [Native 构建与部署](../../node-serv/AIoT-rk3566/field-network/deploy/README.md)：Android 工具链、交叉构建和部署约束。
- [Native 发布说明](../../node-serv/AIoT-rk3566/field-network/deploy/RELEASE.md)：发布物、Build ID、符号和诊断原则。
- [配置模块说明](../../node-serv/AIoT-rk3566/field-network/config/README.md)：APK 与 SSH 管理员共享配置的边界。

状态结构、运行记录或 CLI 语义变化时，同步更新这些文档和兼容性测试。`reason` 是恢复诊断，不是稳定的当前故障码；`status.json` 的现有字节兼容测试说明新增字段也需要显式审查。

## 7. 主机构建与测试

在具备 CMake 和 C++ 编译器的 Linux/WSL 环境，从仓库根目录运行：

```sh
cmake -S node-serv/AIoT-rk3566/field-network/native -B out/native-host -DCMAKE_BUILD_TYPE=Debug
cmake --build out/native-host --parallel 2
ctest --test-dir out/native-host --output-on-failure --no-tests=error
```

Linux 主机应登记六组测试：`policy`、`lease-data`、`dhcp-hook`、`resources`、`wired-lease`、`workflows`。Windows/MinGW 只运行通用三组时，不能声称覆盖 UNIX 的进程、FD 和工作流回归。

复杂安全契约应对应可执行场景。`stop-session-deferral-inactive-retry` 与 `transition-dhcp-stop-session` 共同证明 SSH 安全门在延期和配置切换中的行为；`matching-external-deletion` 证明相同外部地址不会被认领或删除。例如：

```sh
./out/native-host/workflow-test matching-external-deletion
./out/native-host/workflow-test transition-dhcp-stop-session
./out/native-host/workflow-test stop-session-deferral-inactive-retry
```

`wired-lease` 测试没有单项名称参数；运行 `ctest --test-dir out/native-host --output-on-failure -R "^wired-lease$"` 可覆盖 active/unknown 阻止地址与路由变更，以及地址盘点后、删除前会话变化所触发的 fail-closed 复查。该场景与上述 workflow 回归共同作为 SSH 接口注释的证据。

主机工作流使用 fake effects，不执行真实 Android `/proc`、系统命令或驱动。Android 交叉构建另按构建文档执行；交叉构建成功仍不等于实板验收。

## 8. 修改注释或接口时的检查

- 接口注释说明单位、所有权、调用顺序、失败语义和线程/重入边界。
- 安全注释链接同一个公开回归场景，不在多个模块写出相互漂移的规则。
- 只改注释时运行受影响测试，并在最终交付运行完整主机矩阵。
- 若修正文档需要改变行为，停止当前文档提交，另建问题。

## 9. 后续学习目录

这些条目不是当前算法的替代品，也不要求一次读完。需要修改对应实现时，先带着问题阅读一项资料，再结合公开测试和实板证据。

| 学习主题 | 与 Native 的关系及待回答问题 | 精选资料 |
| --- | --- | --- |
| 状态机建模 | 策略的等待、热点、重试和健康状态如何显式转换，而不是堆叠布尔标志？ | David Harel 的 [Statecharts 原始论文](https://doi.org/10.1016/0167-6423(87)90035-9) |
| 单调时钟 | 系统调时、NTP 调整和 suspend 分别怎样影响超时与租约计时？ | Linux [clock_gettime(2)](https://man7.org/linux/man-pages/man2/clock_gettime.2.html) |
| DHCP | Discover/Offer/Request/ACK、续约、重新绑定和失效在协议中如何定义？ | [RFC 2131: Dynamic Host Configuration Protocol](https://www.rfc-editor.org/rfc/rfc2131.html) |
| CIDR 与前缀 | 前缀长度、地址块、聚合和最长前缀匹配的规范语义是什么？ | [RFC 4632: CIDR](https://www.rfc-editor.org/rfc/rfc4632.html)；它是标准而非通俗子网教程 |
| Netlink 与 `/proc` | 事件通知和即时快照分别能证明什么，读取失败为什么不能当作明确空闲？ | [Linux man-pages 索引](https://man7.org/linux/man-pages/index.html) 中的 `netlink(7)`、`proc(5)` |
| 进程组与 `PDEATHSIG` | 进程组/会话如何继承，父线程先退出或凭据变化时信号语义是什么？ | Linux man-pages 的 `credentials(7)` 与 [PR_SET_PDEATHSIG](https://man7.org/linux/man-pages/man2/pr_set_pdeathsig.2const.html) |
| RAII 与资源所有权 | 如何用资源句柄让提前返回和异常路径也确定清理，谁拥有原始指针？ | [C++ Core Guidelines: R.1](https://isocpp.github.io/CppCoreGuidelines/CppCoreGuidelines#Rr-raii) |
| ZIP path traversal | 为什么归档项不能直接拼接到目标目录，绝对路径与 `..` 如何逃逸？ | Snyk Security Research 的 [Zip Slip 原始研究](https://security.snyk.io/research/zip-slip-vulnerability) |
| ELF Build ID | 原始二进制、stripped 二进制和独立调试文件如何通过同一 Build ID 对应？ | GDB 官方 [Separate Debug Files](https://sourceware.org/gdb/current/onlinedocs/gdb.html/Separate-Debug-Files.html) |

## Gradle 验证入口

在 [AIoT-rk3566 根工程](../../node-serv/AIoT-rk3566/README.md)使用 Wrapper。Windows 上运行 `.\gradlew.bat -PhostOnly=true localTest` 可通过 Podman 执行主机测试。使用 Android 工具链时，`.\gradlew.bat localTest -PlocalBackend=ndk` 构建守护进程与调试 APK。配对发布使用 `devicePackage`，详见[部署说明](../../node-serv/AIoT-rk3566/field-network/deploy/README.md)。实板验收另记镜像、配置、网络恢复及 SSH 会话连续性。
