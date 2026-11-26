# Android SSH 网络恢复服务：C++ 与 RAII 重构计划

状态：2026-11-26 已在 `refactor/native-unix-raii` worktree 完成原生服务重构及主机/交叉构建验证，代码保存在该分支；尚未部署，不包含开发板验收。

## Problem Statement

这个程序承担 Android 开发板 SSH 入口的监测和恢复。维护者需要在修改 DHCP、热点或会话保护逻辑时，直接看清接口、状态和资源的所有权。现有代码将多项操作压在一行，混用简写与驼峰命名，类依赖缺省访问权限，资源释放散落在条件分支中，增加了审查和修改成本。

租约模块同时处理环境变量、租约编解码、DHCP 子进程、网络地址和路由、chroot 内 DNS 更新。通用平台模块及主循环也直接管理文件描述符和子进程，因此只修改租约模块无法解决整个服务的资源所有权问题。

当前构建只启用 C++17，没有独立 C 编译单元，也没有已知 C 调用者。直接调用 POSIX C API 是必要的平台交互，不应误判为必须改写或新增跨语言接口。现有目录遍历已经局部使用智能指针，可以作为 RAII 的先例。

现有主机测试覆盖配置解析和策略状态机，但没有租约、进程或文件更新的行为回归。任何结构调整都必须保留 SSH 活动或未知会话期间的链路保护，以及 Android 已管理网络资源优先的约定。

用户已明确的约束：业务代码使用 C++；真实跨语言接口采用 C 链接；资源管理使用 RAII；命名遵循 Google C++ Style；类显式标注实际使用的访问权限区段。

## Solution

范围为整个原生服务，以租约模块为第一条迁移路径。用户已在收到计划后要求创建 issue 并开始重构。

保持 C++17、Android API 30、arm64 和静态 C++ 运行库。把原生资源所有权集中到少量 C++ RAII 类型，保留清晰的 POSIX 实现边界；把租约数据解析与系统副作用分开；最后逐模块迁移命名与格式。每次修改都保持程序可构建、现有测试可运行，不把重命名和生命周期行为调整混在同一提交。

### Approaches

1. **采用：整个原生服务渐进迁移。** 先建立租约回归和共享资源包装，再迁移租约、平台和主循环，最后统一其余命名。能够让共享资源规则一致，代价是提交数较多。
2. **已考虑：只迁移租约及必需的共享封装。** 缩小审阅和实板验证范围，但平台和主循环仍保留原有风格。本次采用整个原生服务范围。

不采用把 POSIX 操作拆成新的 C 业务层的方案：当前没有 C 调用者，这会额外引入跨语言所有权协议，也不利于 RAII。

### Intended module boundaries

- 租约值对象和解析：只处理输入、校验和序列化，不读进程环境或操作网络。
- 租约协调器：决定何时启动 DHCP、应用租约、记录所有权和安全释放。
- 文件更新：负责临时文件所有权、完整写入、同步、原子替换和失败清理。
- 进程执行与监管：分别表达短命命令和长驻 DHCP 子进程的生命周期。
- 平台适配：集中 POSIX、Android 命令和 chroot 交互，向业务层提供 C++ 接口。
- 主循环：持有服务期资源并协调策略，不承担底层句柄清理。

边界按实际副作用设计，不为每个系统调用增加一层公共接口。通过少量执行、存储、时钟与子进程能力替身测试可观察行为，避免把平台适配扩展成通用框架。

## Commits

以下提交说明使用英文；每项都应单独可构建、可测试、可回退。测试随对应能力一起引入。开始前记录现有主机测试及 Android 交叉构建基线，区分环境失败和代码失败。

1. **Make class access sections explicit.** Put public interfaces first and private implementation details afterwards. Add explicit access labels to every class in scope, retaining existing visibility. Do not introduce empty protected sections or expose state. Validation: existing policy tests and Android cross-build; no behavior changes.

2. **Establish native formatting rules.** Add a native-scoped Google-based formatting configuration and record the naming convention separately, since formatting cannot enforce names. Expand compressed statements without changing identifiers or control flow. Validation: formatting check, existing tests, and cross-build; inspect the diff for accidental semantic edits.

3. **Extract lease data parsing without changing its wire format.** Move offer parsing and serialization into a platform-independent unit used by the existing hook and coordinator. Preserve the four-line format, empty fields, and existing acceptance behavior. Add host tests for valid, empty, truncated, and round-trip records. Validation: old tests, new lease data tests, and cross-build.

4. **Separate DHCP hook inputs from the process environment.** Read the environment at the entry point and pass values into a C++ handler. Keep root and hook-marker checks in the production entry path. Test bound, renew, deconfig, nak, ignored events, subnet masks, optional gateways, and the existing DNS limit. Validation: unchanged exit statuses and persisted offers for representative inputs.

5. **Add a narrow lease effects boundary.** Route lease coordination through controllable command, storage, clock, process, and session-check capabilities. Keep the production implementation delegating to current operations. Add behavioral tests for active and unknown sessions, retry timing, Android-owned DHCP, lease changes, and repeated application. Validation: assert resulting network changes and records rather than private method order.

6. **Introduce unique file descriptor ownership.** Add a non-copyable, movable owner with an invalid state, observation, transfer, and reset operations. Keep raw descriptors borrowed only for API calls. Test move, early return, invalid descriptors, and exactly-once close at the ownership boundary. Validation: host ownership tests through a small close adapter, plus cross-build.

7. **Introduce ownership of uncommitted temporary files.** Add a guard that removes only a temporary file successfully created by the current operation and disarms after successful replacement. Keep DNS and general state-file creation flags and permission policies distinct. Test failed creation, write, sync, and rename, including pre-existing temporary files. Validation: original destination survives failure and successful replacements leave no temporary file.

8. **Migrate atomic state-file updates to RAII.** Use the descriptor owner and temporary-file guard in the existing state writer. Retain external return values, permissions, and state-file formats. Document rather than silently strengthen the current concurrency and crash-durability guarantees. Validation: state-file behavior tests and cross-build.

9. **Migrate DNS updates to RAII-safe child scopes.** Move child work into a returning C++ function so local guards run before the child calls _exit. Preserve chroot isolation and replacement of the resolved regular-file target instead of the symlink itself. Keep the parent outside the chroot. Validation: unchanged-content no-op, successful update, invalid input, non-regular target, and cleanup after failures in an isolated Linux or Android environment.

10. **Introduce owned child-process supervision.** Add non-copyable ownership for positive child PIDs with explicit nonblocking observation, waiting, termination, and a defined no-throw destruction policy. Handle interrupted waits and already-reaped children without signalling unrelated processes. Represent command process groups separately from individual DHCP children. Validation: real short-lived child tests on Linux or Android for normal exit, launch failure, explicit stop, and reaping; deterministic adapter tests for interrupted waits.

11. **Migrate the wired DHCP child to its process owner.** Replace manual PID bookkeeping while retaining launch arguments, parent-death signalling, the parent identity check, and the retry interval. Keep address and route cleanup in an explicit session-gated operation. Validation: lease behavior tests, launch failure, unexpected child exit, repeated release, and cross-build.

12. **Split lease coordination into readable operations.** Separate launch eligibility, offer validation, ownership comparison, lease application, and explicit network cleanup. Use Google names for the lease implementation and update callers in the same commit. Preserve status reasons and partial-failure recording. Validation: no destructive changes during active or unknown sessions, no removal of unowned resources, and idempotent application of an unchanged lease.

13. **Migrate command execution to owned pipes and child processes.** Reuse the proven ownership primitives for both pipe ends and command supervision. Preserve process-group termination, timeout, output limits, and command result semantics. Prepare command arguments before launching when possible, and keep the post-fork execution path small. Validation: command success and failure, timeout, output saturation, failed fork, and child reaping on Linux or Android.

14. **Migrate remaining platform resources to RAII.** Adopt interface address lists immediately with an appropriate deleter, retain directory smart-pointer ownership, and use the process owner for hotspot DHCP. Preserve Android-managed hotspot address precedence and session-gated cleanup. Validation: cross-build and isolated behavior tests for externally managed addresses and DHCP lifecycle.

15. **Migrate daemon-lifetime descriptors to RAII.** Own the daemon lock and netlink socket from acquisition through main-loop lifetime, retaining borrowed access for poll and receive. Release the descriptor after failed locking or socket binding. Do not unlink the lock inode as part of ordinary destruction. Validation: duplicate-instance lock behavior and startup failure paths in an isolated target environment.

16. **Apply Google names to platform and entry-point code.** Rename functions, fields, parameters, constants, and enumerators together with their call sites. Replace ambiguous abbreviations with domain terms where useful. Keep external JSON keys, command flags, event names, filenames, and reason strings unchanged. Validation: formatting and naming review, tests, and cross-build.

17. **Apply Google names to policy and configuration code.** Rename internal identifiers and test references without changing state transitions, timing, validation rules, or serialized keys. Keep plain data as structs and use classes for encapsulated stateful behavior. Validation: the complete existing policy/configuration suite and cross-build.

18. **Record target validation and ownership contracts.** Audit remaining raw acquisitions and every _exit path, documenting any intentionally borrowed or kernel-reclaimed resource. Record an Android acceptance run using a rollback binary and an independent management path. Validation includes wired DHCP, lease renewal, fallback access, hotspot SSH, Android-managed addresses, daemon restart, and protection of active or unknown SSH sessions.

第 18 项中的实板验收单独安排；本次在独立 worktree 开始实施，不能将交叉构建结果视作实板验收结果。

## Decision Document

- **Access control:** class defaults to private; struct defaults to public. All class sections used by this project will have explicit access labels, ordered public, protected if needed, then private. The public lease operations remain public and its state and cleanup helpers remain private. No empty access sections are required.
- **Naming:** types use UpperCamelCase; ordinary functions use UpperCamelCase; variables and parameters use snake_case; class data members have a trailing underscore; struct data members do not; constants and enumerators use kUpperCamelCase. Fixed external names and C ABI symbols are documented exceptions. File extensions stay as they are to avoid unrelated build churn.
- **Language boundary:** retain C++ compilation and C++ business interfaces. Use existing system declarations for libc and POSIX APIs. Do not wrap entire system headers or C++ declarations in a new C linkage block. If a real C consumer is introduced, provide a thin guarded C-compatible header and matching C linkage on its C++ implementation, using C-compatible values, explicit ownership, and error codes. No C++ exception may cross that boundary.
- **Hook entry:** the DHCP script invocation is an executable argument and environment contract, not a C function ABI. The current handler therefore remains a C++ function.
- **Resource ownership:** every successful acquisition is immediately adopted by one owner. Owners cannot be copied; movement transfers responsibility and leaves the source empty. Raw descriptors, pointers, and PIDs are borrowed at narrowly scoped call sites.
- **Destruction:** destructors do not throw. Fallible operations such as committing a file or explicitly stopping a process report a result; destruction provides cleanup of the remaining local responsibility. Process destruction has a documented termination and reaping policy and must not silently detach long-lived owned children.
- **Process identity:** only positive, still-owned child PIDs may be signalled; observed exits clear ownership. Interrupted waits, already-reaped children, move assignment, and process-group signalling require explicit handling. Do not signal a stale PID after reaping.
- **Fork and exit:** _exit and successful exec do not unwind ordinary C++ scopes. Child-side file work must finish in a returning function before the final _exit. Pre-fork resource copies must not cause a child destructor to terminate a parent-owned process. Existing close-on-exec descriptors remain close-on-exec. This stays a single-threaded daemon; do not add background threads around fork paths.
- **Persistent network state:** RAII covers in-process ownership of descriptors, buffers, temporary files, and child supervision. Address deletion, route deletion, hotspot switching, and firewall changes remain explicit fallible operations gated by current SSH session safety. Destructors do not unconditionally dismantle the recovery network or delete lease ownership records.
- **Persistence:** retain lease offer and ownership record formats, state paths, config/status JSON, event and CLI contracts, command output limits, timing, and status reason strings. Keep the current restart-recovery ownership distinction between service-created and pre-existing addresses/routes.
- **DNS:** preserve the chroot, resolve symlinks inside it, update only the resolved regular file, retain the existing permission policy and exclusive temporary-file creation, and never remove a temporary path that this invocation failed to acquire.
- **Errors:** retain the current explicit return-value approach. Handling of partial writes, EINTR, and cleanup failures must be documented and tested; any change to externally visible error/retry behavior gets a separate fix commit rather than being hidden in formatting work.
- **Tests:** make the portable data layer testable on the host. Run POSIX resource and process integration tests on Linux or Android; do not claim that Windows substitutes prove chroot, fork, netlink, or Android network behavior.
- **Scope status:** proceed with whole-service migration in an isolated worktree as requested by the user. Preserve existing edits in the original checkout. No board deployment is implied.

## Testing Decisions

Good tests assert externally visible results: accepted/rejected offers, persisted ownership, commands that affect network resources, unchanged external resources, child completion, and cleanup of acquired local resources. Tests should not depend on helper names, private member layout, or arbitrary internal call sequences. Ownership-boundary tests may verify exactly-once release because that is the resource wrapper's contract.

Prior art is the existing lightweight native configuration and policy executable registered with CTest. Keep it running and add focused test executables; avoid adding a large testing framework solely for this refactor. The current host CMake branch excludes platform and lease execution, so new pure units need explicit test targets and actual POSIX integration requires an appropriate target environment.

Required coverage:

- Offer parsing/serialization and hook inputs, preserving current acceptance and DNS filtering behavior.
- Active and unknown SSH sessions block disruptive network changes, including a fresh check immediately before mutation; simulated session changes must exercise that check.
- Wired DHCP launch cadence, Android-owned DHCP precedence, child exit and restart, lease renewal and changed offers.
- Existing versus owned addresses/routes; repeated application; partial success; record-write failures; repeated release.
- Descriptor and process moves, early returns, failed acquisition, interrupted waits, and no duplicate close, reap, or signal.
- Atomic replacement and failed write/sync/rename; preservation of the original destination and cleanup only of owned temporary files.
- DNS target resolution and chroot behavior on Linux or Android, not the developer's real resolver file.
- Command timeout, output cap, process-group cleanup, and stdout/stderr collection.
- Compatibility of status/configuration JSON, hook events and exit codes, command-line entry points, and persisted lease records.

Each implementation commit runs its focused tests and all existing policy/configuration tests; production changes additionally pass the Android ARM64 build with the existing warning policy. Actual board acceptance follows the approved recovery design and covers real public-key SSH over wired, hotspot, and available tailnet paths, including daemon restart and an active session across the recovery window. Build success alone does not establish SSH continuity. Reboot and live network changes require a separate execution/deployment task with an independent recovery path.

The initial planning stage inspected tests and build configuration without executing builds or accessing the board. The implementation-stage validation actually performed is recorded below; planned board checks remain outstanding.

## Implementation Result

2026-11-26 由 Kimi Code 按监督任务约束在指定 worktree 完成实现，Codex 负责设计、审查和独立验证；未访问开发板。

### 最终的五个业务模块

- `WiredRecovery`（`wired_recovery.hpp/.cpp`）协调有线初始化、有线策略、备用地址及租约生命周期。`WiredLease`（`lease.cpp`）保留原有租约行为缝；`WiredLeaseEffects` 提供有线命令、存储、时钟、SSH 新鲜检查和 DHCP 子进程能力。
- `WirelessRecovery`（`wireless_recovery.hpp/.cpp`）统一热点与已保存 Wi-Fi 的互斥策略、重试和热点服务。它保留 Android 外部地址优先、转发隔离及自有 `dnsmasq` 生命周期；`WirelessOperations` 是可替换的无线适配边界。热点停止依次执行新鲜 idle 检查、DHCP 停止、第二次新鲜 idle 检查、`stop-softap`，避免失败清理或会话竞态后继续切换。
- `SshSupervisor`（`ssh_supervisor.hpp/.cpp`）提供会话/监听器观察并节流 init 恢复。`SshOperations::SessionsIdle` 仍执行变更前的新鲜检查；Active 与 Unknown 均不放松保护。
- `ConfigurationCoordinator`（`configuration_coordinator.hpp/.cpp`）持有期望/已应用配置状态，执行 revision 门控、会话保护、显式旧资源清理和原子应用。配置 JSON 格式及原因字符串未变。
- `StatusReporting`（`status_reporting.hpp/.cpp`）为纯函数模块，不拥有状态。输出键、顺序、转义和换行由兼容测试固定。

`main.cpp` 仅负责对象组合、采样、按显式模块顺序调用业务、持久化/报告和事件等待。`platform.cpp`、`lease_platform.cpp` 是 Android/POSIX 具体适配器；`runtime.hpp/.cpp` 提供命令、存储和时钟适配器。依赖由 `main` 持有并以借用引用注入。初始化归入各自恢复模块，循环先处理有线再处理无线，诊断原因取最后一个非空业务结果；接口变更前仍由具体操作复核会话。

### 所有权与资源

- `resources.hpp/.cpp`：`UniqueFd` 和可移动临时文件守卫。fd 在复制路径前即被持有；close 不在 EINTR 后盲目重试；移动赋值清理旧目标并解除源所有权；未提交临时文件仅清理由本次成功创建的路径。
- `process.hpp/.cpp`：`ChildProcess` 非复制，保留非抛出移动构造但删除移动赋值；调用者使用可检查的 `ReplaceWith` 先停止旧子进程，失败时旧目标和替换源都保留原所有权。显式停止/等待处理 EINTR、ECHILD；命令进程组终止与单独 DHCP 子进程分开。析构器只做一次 best-effort 停止/回收，失败时向 stderr 写固定诊断，不再进行其他 PID 操作。`ChildProcessStopper` 是仅围绕停止失败的窄测试缝。
- 管道、netlink socket、daemon lock、地址列表和目录均在获取后立即进入 RAII 所有者。DHCP argv 在 fork 前准备，父子关系检查与 parent-death signal 保留。
- DNS 子进程文件工作在普通 C++ 函数返回后、最终 `_exit` 前完成析构。chroot、符号链接目标、权限和独占临时文件语义保留。
- 地址、路由、热点及防火墙的持久网络变更仍是显式、会话门控操作，不由析构器执行。DHCP 停止失败会保留子进程/网络标签和租约记录，不删除地址或覆盖启动新子进程，后续操作可以重试。

### 实际验证

修改前 Linux 基线为 4/4 通过（policy、lease-data、dhcp-hook、wired-lease），Android 基线构建成功。最终 Linux 使用已安装的 WSL Ubuntu-22.04：

```sh
wsl.exe -d Ubuntu-22.04 -- bash -lc 'cmake -S /mnt/d/workspace/exp-AIoT-rk3566-kimi-refactor/field-network/native -B /tmp/rk3566-kimi-native-debug -G Ninja -DCMAKE_BUILD_TYPE=Debug && cmake --build /tmp/rk3566-kimi-native-debug && ctest --test-dir /tmp/rk3566-kimi-native-debug --output-on-failure'
```

结果为 6/6 通过：`policy`、`lease-data`、`dhcp-hook`、`resources`、`wired-lease`、`workflows`。原有租约断言全部保留并迁移命名；新增覆盖五个模块的公开工作流、Active/Unknown 与新鲜检查、热点停止顺序、Android 地址优先、DHCP 停止失败重试、子进程替换失败保留双方所有权及成功替换、状态 JSON，以及真实 POSIX 描述符/临时文件/子进程移动、关闭、回收、停止、命令超时和 524288 字节输出上限。测试没有修改真实接口或主机 resolver。

最终 Android 构建：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File D:\workspace\exp-AIoT-rk3566-kimi-refactor\field-network\deploy\Build-Native.ps1 -Sdk D:\toolkit\androidsdk -OutputDirectory D:\workspace\exp-AIoT-rk3566-kimi-refactor\out\native-android-reviewed
```

NDK 28.2.13676358 / Clang 19.0.1、API 30、arm64-v8a、`c++_static` 构建成功，生产目标保留 `-Wall -Wextra -Werror`。所有原生 C++ 文件使用 NDK `clang-format` 和 `.clang-format` 的 Google 规则；命名另行审查。生产字符串逐项对比未发现旧字符串缺失，`git diff --check` 通过。

### 验证限制

没有物理开发板验收，没有验证真实 DHCP 续约、热点 SSH 连续性、Android/驱动无线切换或 SELinux 集成。没有在 Linux 主机执行生产 chroot DNS 更新，以避免接触主机 resolver；该路径仅完成代码审查和交叉构建。`/tmp` 构建目录在部分 WSL 调用间被环境清理，因此最终命令包含完整重新配置，而不是依赖缓存。

## Out of Scope

- Changing DHCP selection, SSH authentication or keepalive settings, recovery timing, Wi-Fi band restrictions, or hotspot policy.
- Changing APK, shell administration tools, Tailscale provisioning, init service ownership, SSH host keys, credentials, or release packaging.
- Replacing Android network management, introducing another daemon, adding threads, or creating a general process/network framework.
- Introducing C files or an exported C API without an actual consumer; changing the C++ standard merely to follow the latest style guide's version recommendation.
- Renaming external contracts or adding broad static-analysis suppressions.
- Deploying or rebooting the board as part of writing this plan.
- Silently fixing unrelated network defects under a refactoring commit. If characterization exposes a defect, document it and separate its behavioral fix and regression test.

## Further Notes

The user supplied [Cosine16/Inblank-AgentBuilder](https://github.com/Cosine16/Inblank-AgentBuilder) as the target repository and requested SSH publication, an issue for this plan, and an isolated implementation worktree. The existing release branch is the published baseline; uncommitted changes in the original checkout are outside that baseline.

Naming reference: [Google C++ Style Guide — Naming](https://google.github.io/styleguide/cppguide.html#Naming). Scope uses its naming rules and Google-based formatting while preserving this project's C++17 toolchain. Technical reference for linkage and access defaults: [C++ draft — language linkage](https://eel.is/c++draft/dcl.link), [C++ draft — member access](https://eel.is/c++draft/class.access).
