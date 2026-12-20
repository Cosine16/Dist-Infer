# RK3566 现场通信发布包

在 Windows PowerShell 7 中从仓库根目录运行。现有构建要求 Android NDK r28c、SDK CMake 3.22.1、Build Tools 36.0.0、Android 33 SDK 和 JDK 21。正式升级使用已有发行密钥。新增发布与诊断辅助脚本使用 PowerShell 5.1 兼容语法。

## 部署版本标签

正式版本使用附注标签 `vA.B.C`，例如 `v1.2.3`。预发布版本使用 `vA.B.C-<suffix>`，例如 `v1.2.3-beta`、`v1.2.3-rc.1`。小写 `v` 必填，三段数字使用 ASCII。后缀非空，只允许 ASCII 字母、数字、点和连字符。遵守 Git 标签限制，禁止连续两个点、末尾的点或 `.lock`。拒绝 `1.2.3`、`v1.2.3-`、`v1.2.3.4` 和含空白的值。

Gradle 的 `-PreleaseVersion` 与 PowerShell 的 `-Version` 均传完整标签，Gradle 原样转交 PowerShell 校验。正式版和预发布版均须先审查、构建和验收。标签不可移动或复用，旧标签保持原样。标签仅代表源码基线，设备安装情况另行确认。

**推送前注意**：仓库的 [Linux 工作流](../../../../.github/workflows/dist-infer.yml) 也监听 `v*`。向远端推送同名标签会触发 Linux 流程。仅验证 RK3566 配对包时不要推送标签。以下为本地附注标签示例。

```bash
git tag -a v1.2.3-rc.1 <已验收提交> -m "field-network v1.2.3-rc.1"
```

```powershell
./node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1 -Version v1.2.3-rc.1 -Sdk $sdk -Jdk $jdk -Keystore $keystore
```

例如签名版本 `v1.2.3-rc.1` 生成 `field-network-v1.2.3-rc.1-arm64-v8a.zip` 和 `field-network-v1.2.3-rc.1-arm64-v8a-symbols.zip`。manifest 的版本保留完整标签。预发布与临时签名相互独立。本地验包可用 `-Evaluation` 代替 `-Keystore`，自动生成一次性签名，产物名带 `evaluation`。使用不同签名的 APK 无法直接覆盖同包名的已安装版本。

每次发布同时生成部署 ZIP 和同名 `-symbols.zip`。任一目标已存在时，发布在开始构建前失败；两个归档均完成内容校验后才移入 `dist/`，不会静默覆盖或留下被当作成功发布的半对产物。符号包只保存在开发机，不部署到板端。请始终成对保存两个 ZIP。

| 路径 | 内容 |
| --- | --- |
| `out/build/` | NDK 构建目录、含调试信息的 `field-networkd`、组包暂存 |
| `out/bin/arm64-v8a/<版本>/` | AArch64 `field-networkd` 和签名 `fieldnet.apk` |
| `dist/field-network-<版本>-arm64-v8a.zip` | 部署文件与 `SHA256SUMS` |
| `dist/field-network-<版本>-arm64-v8a-symbols.zip` | 未剥离 `field-networkd`、`manifest.json` 和 `source/` 源码快照 |

manifest 记录版本、evaluation 标记、相关 Git commit/dirty 状态、ABI/API/STL/build type、NDK/Clang/CMake 版本、剥离前后 SHA-256 和 Build ID。源码快照仅允许 native C++/CMake 输入及发布、构建、诊断脚本；不收集凭据、运行状态或无关文档。构建和组包前后均核对实际文件哈希，相关输入发生变化会失败。

## 使用 IDE CMake Tools 构建后发布

需要由 IDE 执行 native 构建时，先捕获收据，再在 IDE 中配置并构建 `field-networkd`，最后显式封存同一收据：

```powershell
$build = "$PWD/out/build/ide-arm64"
$receipt = "$PWD/out/build/ide-arm64-receipt.json"
./node-serv/AIoT-rk3566/field-network/deploy/NativeBuildReceipt.ps1 -Start -BuildDirectory $build -Receipt $receipt -Sdk $sdk
# 在 IDE CMake Tools 中使用上述 build 目录完成 configure/build。
./node-serv/AIoT-rk3566/field-network/deploy/NativeBuildReceipt.ps1 -Seal -BuildDirectory $build -Receipt $receipt -Sdk $sdk
./node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1 -Version v1.2.3-rc.1 -Sdk $sdk -Jdk $jdk -Evaluation -NativeBuildReceipt $receipt
```

IDE 缓存必须来自 `node-serv/AIoT-rk3566/field-network/native`，使用 SDK NDK 28.2.13676358、`arm64-v8a`、`android-30`、`c++_static` 和 `RelWithDebInfo`。`-Seal` 是调用者对“本次 IDE 构建已完成”的显式断言，不是按时间戳信任旧 ELF。封存及发布都会重新检查输入快照、Git 状态、实际 CMakeCache、ELF 哈希、AArch64、Build ID 和 `.debug_info`；收据不可用于已经变化的源码、配置或二进制。不带 `-NativeBuildReceipt` 的普通发布仍沿用 `Build-Native.ps1` 构建流程。

## 离线 tombstone 符号化

```powershell
./node-serv/AIoT-rk3566/field-network/deploy/Resolve-NativeCrash.ps1 -Tombstone $tombstone -SymbolsArchive $symbolsZip -Sdk $sdk -OutputDirectory "$PWD/out/crash-report"
```

输出目录必须不存在。成功后包含 `report.json` 以及保留的 `symbols/source/` 快照；报告给出目标帧的函数、源码行及可继续打开的本地快照路径。解析器先校验符号包 ELF 哈希和 manifest，再要求 tombstone 能提取到唯一且与符号包一致的目标模块 Build ID，随后才把模块相对 PC 传给 NDK `llvm-symbolizer`。目标帧显式携带的 Build ID 必须一致；未携带帧级 ID 时使用已经验证的模块身份。无法提取模块 Build ID 或存在显式不匹配会失败，系统库及不支持的帧仅保留原始记录，不会冒充目标模块帧。

运行 `./tests/ReleaseVersion.Tests.ps1` 可验证版本校验和两个 ZIP 的文件名。可用 `tests/NativeDiagnostics.Tests.ps1` 运行不依赖 Pester、真实 NDK 或设备的行为回归；测试使用临时 fake ELF 和工具，覆盖有效符号化、身份错误、输入变更、安全解压及成对发布失败路径。

## 集成至定制镜像

1. 核对 ZIP 中的 `SHA256SUMS`。将 `bin/` 文件纳入首次开机配置，目标为 `/data/vendor/field-network/bin/`。`field-networkd`、`fieldnetctl` 权限为 `0755`，APK 参照副本为 `0444`，目录为 `0700 root:root`。同时安装 ZIP 中同一份已签名 APK 至 Android 用户 0。
2. 将 `init/rk3566_field_network.rc` 和 `init/fieldnet-config.rc` 集成到 `/vendor/etc/init/`，其中 RC 需使用目标镜像支持的 SELinux 域。`install-init.sh` 是现有工程板的 vendor overlay 安装工具，使用时需提供 ZIP 中完整的 `init/` 目录。
3. 由镜像的设备初始化流程运行 `fieldnetctl init` 并配置设备的 `hotspot.psk`、Ubuntu chroot 和 `rk3566_sshd`。如需 Tailscale，再集成可选的 RC 和 `remote/` 脚本，并另行安装客户端及授权节点。
4. 开机后用 `fieldnetctl status` 确认网络和 SSH 状态，再分别验证有线、热点客户端的真实 SSH 登录。接口和依赖见 ZIP 中的 `INTERFACES.md`，其中的源码路径以关联的 Git 工作树为准。
