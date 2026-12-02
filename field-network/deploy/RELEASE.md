# RK3566 现场通信发布包

在 Windows PowerShell 7 中从仓库根目录运行。现有构建要求 Android NDK r28c、SDK CMake 3.22.1、Build Tools 36.0.0、Android 33 SDK 和 JDK 21。正式升级使用已有发行密钥。

## 部署版本标签

部署源码基线统一使用附注标签 `release/<模块名>/<A.B.C>`，其中 `A.B.C` 为三段数字版本号。例如 `release/field-network/0.1.0` 指向 field-network 模块的 `0.1.0` 部署基线。创建标签的提交必须已经完成该版本要求的审查、构建和验收；标签只标识获准部署的源码基线，不证明任何设备已经安装该版本。

标签创建后不得移动或复用。源码、构建配置或部署内容发生变化时，应递增版本并创建新标签，不得覆盖旧标签。发布命令的 `-Version` 必须与标签末尾的三段版本号一致。

```bash
git tag -a release/field-network/0.1.0 <已验收提交> -m "field-network deployment 0.1.0"
git push origin refs/tags/release/field-network/0.1.0
```

```powershell
./field-network/deploy/Build-Release.ps1 -Version 1.0.0 -Sdk $sdk -Jdk $jdk -Keystore $keystore
```

本地验包可用 `-Evaluation` 代替 `-Keystore`，自动生成一次性签名，产物名带 `evaluation`。使用不同签名的 APK 无法直接覆盖同包名的已安装版本。

| 路径 | 内容 |
| --- | --- |
| `out/build/` | NDK 构建目录、含调试信息的 `field-networkd`、组包暂存 |
| `out/bin/arm64-v8a/<版本>/` | AArch64 `field-networkd` 和签名 `fieldnet.apk` |
| `dist/field-network-<版本>-arm64-v8a.zip` | 部署文件与 `SHA256SUMS` |

## 集成至定制镜像

1. 核对 ZIP 中的 `SHA256SUMS`。将 `bin/` 文件纳入首次开机配置，目标为 `/data/vendor/field-network/bin/`。`field-networkd`、`fieldnetctl` 权限为 `0755`，APK 参照副本为 `0444`，目录为 `0700 root:root`。同时安装 ZIP 中同一份已签名 APK 至 Android 用户 0。
2. 将 `init/rk3566_field_network.rc` 和 `init/fieldnet-config.rc` 集成到 `/vendor/etc/init/`，其中 RC 需使用目标镜像支持的 SELinux 域。`install-init.sh` 是现有工程板的 vendor overlay 安装工具，使用时需提供 ZIP 中完整的 `init/` 目录。
3. 由镜像的设备初始化流程运行 `fieldnetctl init` 并配置设备的 `hotspot.psk`、Ubuntu chroot 和 `rk3566_sshd`。如需 Tailscale，再集成可选的 RC 和 `remote/` 脚本，并另行安装客户端及授权节点。
4. 开机后用 `fieldnetctl status` 确认网络和 SSH 状态，再分别验证有线、热点客户端的真实 SSH 登录。接口和依赖见 ZIP 中的 `INTERFACES.md`，其中的源码路径以关联的 Git 工作树为准。
