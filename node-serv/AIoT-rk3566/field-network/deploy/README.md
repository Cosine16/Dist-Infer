# RK3566 安装和验证

## Gradle 构建模式

从 AIoT-rk3566 根目录打开 Android Studio，Gradle JVM 选择 JDK 21（不要使用本机默认的 JDK 25）。Wrapper 固定 Gradle 8.9，AGP 8.7.3 默认加载应用和配置库，不再需要 androidIde。设置 ANDROID_HOME 或在根目录 local.properties 中填写 sdk.dir。原 field-network 下的本机属性不会自动迁移。

| 目标 | 在 AIoT-rk3566 下执行 | 结果 |
| --- | --- | --- |
| 查看模块 | `.\gradlew.bat projects` | 应用、配置库和 Native |
| 调试 APK | `.\gradlew.bat :field-network:android:assembleDebug` | field-network/android/build/outputs/apk/debug/android-debug.apk |
| 配置回归 | `.\gradlew.bat :field-network:config:connectedDebugAndroidTest` | 在已连接的测试设备或模拟器上运行；只编译可改用 assembleDebugAndroidTest |
| 主机测试 | `.\gradlew.bat -PhostOnly=true localTest` | 仅加载 Native，使用已启动的 Podman 运行 Linux 测试，无需 Android SDK |
| 交叉编译 | `.\gradlew.bat localTest -PlocalBackend=ndk` | Native 模块 build/local-ndk/native 下的 ARM64 daemon 和应用调试 APK，不执行板端程序 |
| 评估包 | `.\gradlew.bat devicePackage "-PreleaseVersion=v1.0.0-rc.1" -Pevaluation=true` | 临时签名，不用于升级 |
| 正式包 | `.\gradlew.bat --no-daemon --console=plain devicePackage "-PreleaseVersion=v1.0.0" "-Pkeystore=$keystore"` | 从终端读取签名密码，不能同时选择评估模式 |

发包使用 AGP 未签名 Release APK，由原签名流程验证并在仓库 dist 下生成部署和符号 ZIP。可传 `"-PnativeBuildReceipt=$receipt"` 复用已封存的 Native 构建，否则发布脚本构建一次。原 PowerShell 发布入口仍可直接使用，内部会调用 Wrapper。回退时成对恢复上一版部署包与符号包，不混用不同版本的符号。

离线时可传 ` .\gradlew.bat -PhostOnly=true localTest "-PpodmanToolchainImage=<本地镜像名>"`，复用本机已有的 Linux 镜像；该镜像需包含 CMake 3.22+、C++17 编译器和 make，不会拉取镜像或安装软件包。

NDK 与发包模式使用现有 Windows 工具链：SDK 默认读 `ANDROID_HOME`，脚本可传 `"-Psdk=$sdk"`（应与 AGP 使用的 SDK 一致）；JDK 默认使用 Gradle JVM，也可传 `"-Pjdk=$jdk"`。需要 NDK 28.2.13676358、SDK CMake 3.22.1、Android SDK Platform 33 和 Build Tools 36.0.0。正式签名别名默认是 `fieldnet`，可用 `-PkeyAlias=别名` 覆盖。NDK 模式和发包模式都会沿用现有脚本更新 clangd 编译数据库的行为。

构建不会连接设备。解压部署 ZIP 后按 [发布说明](RELEASE.md) 和下文安装；网络恢复、SSH 连续性与镜像集成仍须实板验收。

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
