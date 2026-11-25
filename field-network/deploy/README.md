# RK3566 安装和验证

开发机使用 NDK r28c 的 Clang 交叉编译。执行 Build-Native.ps1，默认输出位于 Windows 临时目录 rk3566-field-network-arm64。保留带符号的构建副本，只向设备部署已核对架构的 ARM64 构件。主机 LLDB 随该 NDK 安装；调试与常态运行分别测量资源。

本板的 Android 11 init 服务可使用现有调试镜像已经使用的 su SELinux 域。部署到其他板前核对域策略。服务定义位于 rk3566_field_network.rc，启动点为 sys.boot_completed=1。准备 APK、共享配置、口令、二进制及状态目录后，先以 --observe 采样，再测试 --run。验证厂商 overlay 挂载与恢复入口后才安装开机定义。原板已有 SSH 服务单独负责 Ubuntu chroot 挂载与 SSH 生命周期。

串口排查曾发现 Ubuntu chroot 中的 sshd 入口为空。备份入口后改用通过配置自检的 sshd 实体文件，再从 Windows 用既有公钥和已核验的主机指纹完成有线登录。重启验收须在保活服务安装后进行。

板端约 1956 MiB 内存。空闲内存和进程 RSS 概念不同，验收时分别记录 /proc/meminfo 的 MemAvailable、守护进程 /proc/PID/status 的 VmRSS 和空闲期 CPU 时间。板端时钟曾停留在 2024 年，需要在远程节点 TLS 登录前校时。

### 当前部署记录

Windows ICS 已验证可为板端分配 DHCP 地址、网关和 DNS。Ubuntu 经该出口接入 Tailscale，Windows 端使用既有 ED25519 主机指纹和 SSH 公钥成功执行远程命令。两端本次共享现场上行。

原生服务使用 NDK Clang 19.0.1、API 30、静态 C++ 运行库构建。实机状态文件显示 appliedRevision=1、wired DHCP lease applied、tailnetState=Running。一次采样中原生服务 RSS 为 3108 KiB，tailscaled 为 45064 KiB。三个 init 文件已安装于现有 vendor overlay，内容比对通过，挂载已恢复只读。当前 APK 为评估签名，长期分发前需固定发布密钥。开机恢复、外部热点接入与另一互联网出口的 SSH 仍需单独验收。
