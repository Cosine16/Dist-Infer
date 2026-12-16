# RK3566 Tailscale 与 Windows 连接卡

## 安装

Windows 调试机从 [Tailscale 官方稳定发布目录](https://pkgs.tailscale.com/stable/) 下载 `tailscale_1.104.7_arm64.tgz`。该版本的[官方 SHA-256](https://pkgs.tailscale.com/stable/tailscale_1.104.7_arm64.tgz.sha256) 为 `d6bed2720310b328b861f943d7b4016c5358a9bad60575eb51e8143b79068484`。升级时同时审查版本、校验值和回滚目标。

通过固定 ED25519 主机密钥的有线 SSH，将压缩包、`install-node.sh`、`start-node.sh` 传入 Ubuntu 的 root 私有临时目录。在该目录执行以下命令。

```sh
sh install-node.sh ./tailscale_1.104.7_arm64.tgz
install -m 0755 start-node.sh /opt/field-tailscale/start-node.sh
```

板端 Android init 使用 `rk3566_tailscale.rc`。按该板既有 vendor 启动文件的备份和恢复流程安装到 `/vendor/etc/init/`，还原 SELinux 上下文，重启后检查 `getprop init.svc.rk3566_tailscale`。本板调试镜像沿用 rk3566_sshd 的 su 域，启动器依赖同一个 /data/ubuntu chroot 内已经挂载的 /dev、/proc、/sys。重启前可在已验证的 Ubuntu SSH 终端以前台方式运行 `/opt/field-tailscale/start-node.sh`，在第二个有线 SSH 终端查询状态。

为开发板提供有效的互联网出口、DNS 和正确的 UTC 时间。由获准的管理员在有线 SSH 终端执行以下命令，然后在本人浏览器中完成控制台授权。域名参数可以换成本设备的资产编号。请在 tailnet 访问策略中授权指定现场电脑访问该板 TCP 22。

```sh
TS=/opt/field-tailscale/current/tailscale
SOCK=/run/field-tailscale/tailscaled.sock
"$TS" --socket="$SOCK" up --hostname=rk3566-field --accept-dns=false --accept-routes=false --ssh=false
"$TS" --socket="$SOCK" status
"$TS" --socket="$SOCK" ip -4
```

登录网址只显示给当前授权人。节点身份保存在 root 私有的 `/var/lib/field-tailscale`。在另一互联网出口使用已登记公钥的电脑登录节点 TCP 22，使用板端原 ED25519 公钥校验身份。重启后复测同一节点和地址。离线和上游探测失败时继续沿用有线及热点恢复流程。

回退时先通过本地管理通道执行 Android `stop rk3566_tailscale`，再还原先前备份的启动文件。升级可将 `/opt/field-tailscale/current` 恢复到已验证的前一版本，保留节点身份。设备退役时由管理员在控制台撤销授权。

## 连接卡与标签

在 Windows PowerShell 7 使用该板已登记的 SSH 私钥和只包含可信板端公钥的 known_hosts，执行以下命令。配置需要已经发布到板端。每台现场电脑应提前登记自己的 SSH 公钥。

```powershell
./New-DeviceCard.ps1 -IdentityFile $keyPath -KnownHosts $knownHostsPath -BoardAddress 192.168.137.203
```

脚本通过固定主机公钥的 SSH 获取已部署的热点信息；如果板端报告 tailnet 在线，再使用同一主机公钥通过虚拟地址实际执行 SSH 命令。未通过时卡面显示“待验证”。发放前实际连接一次热点并验证显示的有线备用地址。账号获准的维护人员可以使用输出的 HTML 路径离线查看和打印。打印页面即随板标签，采用当前电子卡的相同设备和凭据版本。每次轮换热点口令后重新生成并替换实体标签和各授权接收人的旧电子卡。

HTML 文件包含明文热点口令，仅保存在当前账户 LocalAppData 下的私有目录。打印到可信打印机，预发副本只交给获准的现场电脑。程序输出仅含路径。不要将成品卡或节点身份提交到 Git。
