# 现场网络管理端

使用 `../android/build.ps1` 生成 Android 11 APK。单次签名的评估 APK 可重复安装同一文件。需要长期升级时，使用保管好的发布密钥在 Windows 构建，替换设备上的两份 APK 并重启配置服务。镜像集成入口见 [现场通信组件接口](../INTERFACES.md)。

```powershell
../android/build.ps1 -Sdk D:/toolkit/androidsdk -Jdk 'C:/Program Files/Java/jdk-21.0.12' -OutputApk ./fieldnet-release.apk -Keystore C:/private/fieldnet-release.p12 -Alias fieldnet
```

## 安装布局

| 板端位置 | 内容和权限 |
| --- | --- |
| /data/vendor/field-network | root:root，0700，专用真实目录 |
| /data/vendor/field-network/bin | root:root，0700，专用真实目录 |
| /data/vendor/field-network/bin/fieldnet.apk | 已核验签名的 APK 参照副本，root:root 0444 |
| /data/vendor/field-network/bin/fieldnetctl | 此目录的同名 Android shell 启动器，root:root 0755 |
| /vendor/etc/init/fieldnet-config.rc | Android init 服务，root:root 0644 |
| 用户 0 的已安装应用 | 包名 org.rk3566.fieldnet，用包管理器安装同一 APK 文件 |

在 Android root shell（Ubuntu 管理员从维护通道进入此上下文）执行以下命令。使用 Android 自身的 app_process、包管理器和挂载命名空间。先完成目录和构件安装，再运行初始化；首次读取需成功返回 revision 1。热点独立口令由部署端单独写入 `hotspot.psk`。

```sh
apk=/data/vendor/field-network/bin/fieldnet.apk
/system/bin/pm install --user 0 -r -S "$(wc -c < "$apk")" < "$apk"
/system/bin/sh /data/vendor/field-network/bin/fieldnetctl init
/system/bin/sh /data/vendor/field-network/bin/fieldnetctl get
```

本板从 Ubuntu SSH root 会话可运行 `chroot /proc/1/root /system/bin/sh /data/vendor/field-network/bin/fieldnetctl get`。启动器在缺少 BOOTCLASSPATH 时从 Android 镜像自带的 /init.environ.rc 加载 ART 所需路径。本次板端验证中 CLI 和 APK 均读到版本 1，非授权 UID 无法读取，旧版本和网段重叠写入均被拒绝，活动配置字节保持一致。

init 在导入 rc 后按 late_start 类启动 fieldnet_config。现场策略与 SSH 生命周期属于原生守护进程。Java 配置服务保持本地监听并额外占用一份 ART 进程内存，需在板端测量。界面仅在打开或点击刷新时读取状态。状态缺失时配置仍可单独读取。

## 配置与并发

`get` 输出含 revision 的完整 JSON，修改后以标准输入送入 `put`。例如先将 `get` 的输出保存在管理员私有文件中，编辑 `hotspotIdleSeconds`，再执行：

```sh
/system/bin/sh /data/vendor/field-network/bin/fieldnetctl put < /data/local/tmp/fieldnet-edited.json
/system/bin/sh /data/vendor/field-network/bin/fieldnetctl status
```

每次提交在同一文件锁内核验版本，成功后 revision 加一。重复提交旧文档返回非零。修改前配置保存在 `config.previous.json`，两个文件分别原子替换并同步。恢复历史配置时，将历史文档的 revision 改为当前版本再提交。新增、缺失或重复字段、非整型时间、回环/重复接口、重叠的静态 CIDR 和无效主机地址会被拒绝。可用的私有地址前缀为 /16 至 /30。DHCP 等待范围 5–600 秒，热点空闲 30–86400 秒，STA 重试 5–300 秒，故障确认 5–600 秒。运行时与已有关联路由的冲突及安全生效时刻由原生服务判断。状态中的 appliedRevision 可与保存结果比较。

## 权限和验收

应用预期使用主用户的本机锁屏凭据确认保存，未设置锁屏凭据时仍可通过 Android root CLI 管理。APK 不申请网络权限或 root 授权。配置服务使用内核 Unix socket 对端 UID、包私有目录属主，以及软件包管理器返回的安装路径内容 SHA-256 与 root 私有参照进行比对。应用检查服务端 UID 为 0。更新参照后须重启服务刷新摘要。对此设备具备 root 的进程属于受信任管理员。

示例 rc 使用本工程板已有的 `u:r:su:s0`。SELinux enforcing 镜像需要针对 app_process 启动、包查询、应用目录元数据、私有配置文件、Unix 流套接字访问配置专用策略。普通应用能否在目标系统使用该本地 socket 必须实测。未提供量产设备 SELinux 策略。安装构件前核验 APK 签名及 SHA-256，确保两个路径的副本一致。

板端验收时，用两份相同 revision 的草稿同时提交，核对只有一份成功，旧版备份完整；提交重叠 CIDR 后核对活动 JSON 未变。打开界面核对状态，取消与完成凭据确认各一次，并在现有 SSH 会话期间检查 appliedRevision 的延迟生效。未授权 Android 应用应无法读取或提交；关闭界面后原生恢复仍应工作。
