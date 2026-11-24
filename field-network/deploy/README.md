# RK3566 安装和验证

开发机使用 NDK r28c 的 Clang 交叉编译。执行 Build-Native.ps1，默认输出位于 Windows 临时目录 rk3566-field-network-arm64。保留带符号的构建副本，只向设备部署已核对架构的 ARM64 构件。主机 LLDB 随该 NDK 安装；调试与常态运行分别测量资源。

本板的 Android 11 init 服务可使用现有调试镜像已经使用的 su SELinux 域。部署到其他板前核对域策略。服务定义位于 rk3566_field_network.rc，启动点为 sys.boot_completed=1。准备 APK、共享配置、口令、二进制及状态目录后，先以 --observe 采样，再测试 --run。验证厂商 overlay 挂载与恢复入口后才安装开机定义。原板已有 SSH 服务单独负责 Ubuntu chroot 挂载与 SSH 生命周期。

2026-11-24 串口排查发现 /data/ubuntu/usr/sbin/sshd 长度为零，sshd.real 长度 921184 字节，配置自检成功。原空入口已备份为 sshd.before-field-network，随后将入口原子替换为指向 sshd.real 的相对符号链接。已从 Windows 两次用既有公钥和记录的主机指纹登录 192.168.137.203。当前有线地址由临时命令设置，重启验收须在保活服务安装后进行。

板端约 1956 MiB 内存。空闲内存和进程 RSS 概念不同，验收时分别记录 /proc/meminfo 的 MemAvailable、守护进程 /proc/PID/status 的 VmRSS 和空闲期 CPU 时间。板端时钟曾停留在 2024 年，需要在远程节点 TLS 登录前校时。

### 当前部署记录

Windows ICS 已通过 DHCP 分配 192.168.137.186/24，网关与 DNS 均为 192.168.137.1。Ubuntu 经该出口访问 Tailscale 登录服务返回 HTTP 302，板端时间已同步。板端节点 rk3566-field 的虚拟地址为 100.103.238.56，Windows 端已使用原 ED25519 主机指纹和原 SSH 公钥成功执行远程命令。两端本次共享现场上行。

原生服务使用 NDK Clang 19.0.1、API 30、静态 C++ 运行库构建。实机状态文件显示 appliedRevision=1、wired DHCP lease applied、tailnetState=Running。一次采样中原生服务 RSS 为 3108 KiB，tailscaled 为 45064 KiB。三个 init 文件已安装于现有 vendor overlay，内容比对通过，挂载已恢复只读。当前 APK 为评估签名，长期分发前需固定发布密钥。开机恢复、外部热点接入与另一互联网出口的 SSH 仍需单独验收。
