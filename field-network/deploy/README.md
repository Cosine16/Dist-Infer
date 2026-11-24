# RK3566 安装和验证

开发机使用 NDK r28c 的 Clang 交叉编译。执行 Build-Native.ps1，默认输出位于 Windows 临时目录 rk3566-field-network-arm64。保留带符号的构建副本，只向设备部署已核对架构的 ARM64 构件。主机 LLDB 随该 NDK 安装；调试与常态运行分别测量资源。

本板的 Android 11 init 服务可使用现有调试镜像已经使用的 su SELinux 域。部署到其他板前核对域策略。服务定义位于 rk3566_field_network.rc，启动点为 sys.boot_completed=1。准备 APK、共享配置、口令、二进制及状态目录后，先以 --observe 采样，再测试 --run。验证厂商 overlay 挂载与恢复入口后才安装开机定义。原板已有 SSH 服务单独负责 Ubuntu chroot 挂载与 SSH 生命周期。

2026-11-24 串口排查发现 /data/ubuntu/usr/sbin/sshd 长度为零，sshd.real 长度 921184 字节，配置自检成功。原空入口已备份为 sshd.before-field-network，随后将入口原子替换为指向 sshd.real 的相对符号链接。已从 Windows 两次用既有公钥和记录的主机指纹登录 192.168.137.203。当前有线地址由临时命令设置，重启验收须在保活服务安装后进行。

板端约 1956 MiB 内存。空闲内存和进程 RSS 概念不同，验收时分别记录 /proc/meminfo 的 MemAvailable、守护进程 /proc/PID/status 的 VmRSS 和空闲期 CPU 时间。板端时钟曾停留在 2024 年，需要在远程节点 TLS 登录前校时。
