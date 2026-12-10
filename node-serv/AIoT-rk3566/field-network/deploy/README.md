# RK3566 安装和验证

开发机使用 NDK r28c 的 Clang 交叉编译。执行 Build-Native.ps1，默认输出位于 Windows 临时目录 rk3566-field-network-arm64。发布时保留带符号的构建副本，并同时生成不部署到板端的 `-symbols.zip`；只向设备部署已核对架构的 ARM64 构件。主机 LLDB 随该 NDK 安装；调试与常态运行分别测量资源。

### 发布符号与离线诊断

`Build-Release.ps1` 现在配对生成原有部署 ZIP 和同名 `-symbols.zip`，后者包含未剥离 ELF、Build ID/哈希清单及精确源码快照。普通构建入口不变；需要通过 IDE CMake Tools 验证已完成构建时，按 [发布说明](RELEASE.md) 使用 `NativeBuildReceipt.ps1 -Start`、IDE 构建、`-Seal`（显式完成断言）、`Build-Release.ps1 -NativeBuildReceipt` 的顺序。receipt 会核对实际缓存配置、ELF 和构建前后输入，不以时间戳作为构件证明。

本地 tombstone 使用 `Resolve-NativeCrash.ps1` 配合符号 ZIP 和 NDK 离线解析。脚本先验证 ELF 及目标模块 Build ID，仅符号化本模块相对 PC，保留系统帧，并输出报告和源码快照。完整命令、非覆盖输出约束及脚本回归测试入口见 [RELEASE.md](RELEASE.md)。

### clangd 编译数据库

原生项目使用 CMake 3.22+、Ninja、C++17，Android 构建目标为 arm64-v8a / API 30，链接静态 C++ 运行库。构建定义在 [CMakeLists.txt](../native/CMakeLists.txt)。CMake 默认启用 `CMAKE_EXPORT_COMPILE_COMMANDS`；现有 Ninja 构建可直接导出编译数据库，无需 Bear 拦截编译。

在仓库根目录执行：

```powershell
.\node-serv\AIoT-rk3566\field-network\deploy\Build-Native.ps1
```

SDK 默认取 `ANDROID_HOME`，也可用 `-Sdk` 指定。[构建脚本](Build-Native.ps1) 在 CMake 配置成功后，将构建目录中的 `compile_commands.json` 同步到仓库根目录，随后编译。自定义 `-OutputDirectory` 也会同步。数据库保留实际 NDK 编译器、目标架构、sysroot 和宏定义。

clangd 只认仓库根目录这一份数据库，因此它必须是 **Android 构建**的：主机目标的测试工程不编译 `main.cpp`、`platform.cpp`、`lease_platform.cpp`，这些文件缺少条目时只能由 clangd 推断参数，`<sys/prctl.h>` 一类头文件会解析失败。用 `-ConfigureOnly` 只配置、不编译，并固定输出目录：

```powershell
.\node-serv\AIoT-rk3566\field-network\deploy\Build-Native.ps1 -ConfigureOnly -OutputDirectory out\clangd-android
```

`.vscode/settings.json` 把 CMake Tools 的主机数据库改写到 `.cache/host-compile-commands.json`，避免它覆盖根目录这一份；同时停用 C/C++ 扩展的 IntelliSense，只保留 clangd。`.clangd` 去掉 `-Werror`，避免诊断用 clang 与 NDK clang 版本差异造成的误报。需打开仓库根目录（而非 `node-serv/AIoT-rk3566/field-network/native`）才能找到数据库。编译数据库含本机绝对路径，已加入 Git 忽略，每个 checkout/worktree 应自行生成。仓库外的只读附件不在此数据库的源文件范围内，应打开原始源码以获得准确诊断。

本板的 Android 11 init 服务可使用现有调试镜像已经使用的 su SELinux 域。部署到其他板前核对域策略。服务定义位于 rk3566_field_network.rc，启动点为 sys.boot_completed=1。准备 APK、共享配置、口令、二进制及状态目录后，先以 --observe 采样，再测试 --run。验证厂商 overlay 挂载与恢复入口后才安装开机定义。原板已有 SSH 服务单独负责 Ubuntu chroot 挂载与 SSH 生命周期。

串口排查曾发现 Ubuntu chroot 中的 sshd 入口为空。备份入口后改用通过配置自检的 sshd 实体文件，再从 Windows 用既有公钥和已核验的主机指纹完成有线登录。重启验收须在保活服务安装后进行。

板端约 1956 MiB 内存。空闲内存和进程 RSS 概念不同，验收时分别记录 /proc/meminfo 的 MemAvailable、守护进程 /proc/PID/status 的 VmRSS 和空闲期 CPU 时间。板端时钟曾停留在 2024 年，需要在远程节点 TLS 登录前校时。

### 当前部署记录

Windows ICS 已验证可为板端分配 DHCP 地址、网关和 DNS。Ubuntu 经该出口接入 Tailscale，Windows 端使用既有 ED25519 主机指纹和 SSH 公钥成功执行远程命令。两端本次共享现场上行。

原生服务使用 NDK Clang 19.0.1、API 30、静态 C++ 运行库构建。实机状态文件显示 appliedRevision=1、wired DHCP lease applied、tailnetState=Running。一次采样中原生服务 RSS 为 3108 KiB，tailscaled 为 45064 KiB。三个 init 文件已安装于现有 vendor overlay，内容比对通过，挂载已恢复只读。当前 APK 为评估签名，长期分发前需固定发布密钥。开机恢复、外部热点接入与另一互联网出口的 SSH 仍需单独验收。
