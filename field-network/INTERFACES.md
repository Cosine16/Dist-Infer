# RK3566 现场通信组件接口

本文记录当前实现，供定制 Android 11 ARM64 镜像集成。现场电脑经有线或现场调试热点访问 Ubuntu OpenSSH。板端服务管理网络和本机配置，镜像工程提供运行环境与设备个性化数据。

## 镜像侧入口

| 接口 | 当前约定 | 实现 |
| --- | --- | --- |
| 服务启动 | `/vendor/etc/init/rk3566_field_network.rc` 在 `sys.boot_completed=1` 后启动 `/data/vendor/field-network/bin/field-networkd --run`。`--observe` 可单次采样。 | [init 定义](deploy/rk3566_field_network.rc)、[进程入口](native/main.cpp) |
| 配置和状态 | Android root 通过 `/system/bin/sh /data/vendor/field-network/bin/fieldnetctl init\|get\|put\|status` 调用。`put` 从标准输入读完整 JSON，校验当前 `revision` 后递增。 | [CLI](config/fieldnetctl)、[读写实现](config/src/org/rk3566/fieldnet/Store.java) |
| APK 管理 | `fieldnet_config` 通过 ART 启动配置服务。`org.rk3566.fieldnet` 使用 Android abstract Unix socket `org.rk3566.fieldnet.config.v1`，支持 `get`、`put`、`status`。服务校验 UID 和 APK 摘要。镜像需准备同一份已签名 APK 的安装副本和受限参照副本。 | [服务定义](config/fieldnet-config.rc)、[配置代理](config/src/org/rk3566/fieldnet/Broker.java) |
| 现场数据通道 | 有线或热点 IP 上的 TCP 22。`rk3566_sshd` 由镜像提供，负责 Ubuntu chroot 和 OpenSSH 生命周期。守护进程检查监听与会话，必要时请求 init 启动 `rk3566_sshd`。 | [SSH 检查与恢复](native/ssh_supervisor.cpp) |
| 远程访问（可选） | `rk3566_tailscale` 独立启动。节点安装、授权和身份存储由远程接入流程负责。 | [远程接入说明](remote/README.md) |

## 配置、状态和设备数据

- `/data/vendor/field-network/` 是 root 私有目录。`config.json` 是期望配置，`applied.json` 是最近成功应用的配置。配置格式为 `version: 1`，包含接口名、备用 CIDR、热点 CIDR 和 SSID，以及 DHCP 等待、热点空闲、STA 重试、链路故障确认时间。字段和约束见 [原生校验](native/config.cpp) 和 [配置端说明](config/README.md)。
- 业务集成可先使用 `fieldnetctl status` 拉取快照。常用字段为 `ready`、`ethernetCarrier`、`ethernetAddress`、`wifiAddress`、`hotspotActive`、`hotspotAddress`、`sshListening`、`sessionState` 和 `appliedRevision`。热点连接以实际地址为准。`mode` 表示策略阶段，`reason` 用于诊断。当前状态结构没有独立版本号或订阅接口。见 [状态序列化](native/status_reporting.cpp)。
- `hotspot.psk`、SSH 主机私钥和授权公钥、每台板的 Tailscale 节点身份，应由设备初始化流程写入各自的存储位置。`daemon.lock`、`healthy.boot`、`wired.offer`、`wired.owned` 和 `dhcp.leases` 由运行时维护。

## 定制镜像需要验证的依赖

- Android init、SELinux、ART 和 `/data` 挂载。现有 RC 使用调试镜像的 `u:r:su:s0` 域，定制镜像需确认可用域以及进程、文件、socket、网络操作权限。
- Linux Netlink、`/sys/class/net`、`/proc/net/tcp*`，以及板端 `ip`、`iw`、`cmd wifi`、`wpa_cli`、BusyBox 的 `arping`／`udhcpc` 和热点回退所用的 `dnsmasq`。具体命令和路径见 [平台适配](native/platform.cpp)、[有线恢复](native/wired_recovery.hpp)、[无线恢复](native/wireless_recovery.cpp) 和 [有线租约](native/lease.cpp)。
- 首次开机分别验证有线 DHCP、无 DHCP 的有线备用地址、热点客户端获取地址和 SSH 登录、活跃 SSH 对网络切换的保护，以及配置提交后 `appliedRevision` 的变化。
