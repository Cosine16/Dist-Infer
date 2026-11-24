# RK3566 板端 AgentArts 构建
开发板 3566X 报告 rockchip,rk3566-evb2-lp4x-v10，Android API 30，Ubuntu 24.04 ARM64，内核 4.19.232。实测 CONFIG_PID_NS 未启用。SDK 0.1.11 使用 /opt/agentarts-venv；依赖快照见 scripts/edge-builder/requirements.lock。构建使用 Ubuntu 的 umoci、skopeo、tar、动态链接器和系统 Python 3.12。
在板上打开 AgentArts Builder，点击 Build ARM64 image，再点 Refresh status。运行中重复点击不会触发第二次构建。页面只监听 127.0.0.1:18766。源文件在 /home/dev-prog16/edge-builder/app.py，镜像在同目录 agent.tar。修改智能体时，将应用依赖装到同一虚拟环境；构建脚本当前只复制 app.py，不会自动包含项目其他模块或资源。默认程序回显消息，供验证请求协议。
如果板子重启，在 Ubuntu 中以 dev-prog16 执行以下命令重新启动后端，再打开 APK：
    cd /home/dev-prog16/edge-builder && nohup python3 ui.py >ui.log 2>&1 </dev/null &
也可以直接在该目录执行 bash build.sh。构建从系统 Python、标准库、运行所需共享库和 venv 打包。镜像发布可按华为云手动部署流程推送 SWR，再选择该镜像创建 Runtime。实际项目应使用自己的依赖、模型配置与凭据。
华为云说明 https://support.huaweicloud.com/qs-agentarts/agentarts_04_0004.html
运行示例 https://support.huaweicloud.com/highcode-agentarts/agentarts_10_056.html
本地正文是交接记录中保存的网页内容；两个 2191 字节 HTML 为安全验证页面。板卡实际设备树在 docs/rk3566/3566X-running.dtb。
