# 本地推理节点实验

这是探索版本：物理设备可以声明多个角色（推流、处理、调度、监控、推理），本实验入口只启动推理服务，尚未实现节点注册或多节点服务调度。scheduler 监视器和维护者阅读路径见 [cluster 维护者指南](../../docs/guides/cluster-maintainer.md)。

Windows 电脑通过 llama.cpp 启动 Qwen3.5 0.8B Q8_0。监听地址和端口必须显式提供，脚本不再猜测默认地址。例如，为本机 scheduler 启动独立后端：`powershell -File cluster-ctl/spike/start-inference.ps1 -ListenAddress 127.0.0.1 -Port 18081`。然后把 scheduler 的 `backends[].url` 配置为同一来源的 `http://127.0.0.1:18081/v1/chat/completions`；`health_path` 可显式配置为 `/health`。端口只是地址，不证明服务身份。服务无鉴权和 TLS，仅供可信隔离网络实验。停止服务使用 Ctrl+C。

模型及运行程序保存在 `.cache/`，不纳入 Git。模型来源：https://huggingface.co/ggml-org/Qwen3.5-0.8B-GGUF ，llama.cpp 来源：https://github.com/ggml-org/llama.cpp/releases/tag/b12758 。

板端直连实验应显式选择现场地址和空闲端口，例如 `-ListenAddress 192.168.137.1 -Port 8080`，然后通过 HTTP 访问 `http://192.168.137.1:8080/v1/chat/completions`。请求体例如：

```json
{"model":"local","messages":[{"role":"user","content":"你好，请用一句话介绍自己。"}],"max_tokens":64}
```

网络地址、主机防火墙和板端连接应以实际状态为准；现有 field-network 只提供网络及 SSH，不负责推理。

2026-12-03 验证：模型 SHA-256 与来源页面一致；本机健康检查和聊天请求成功。板端 `eth0` 为 `192.168.137.203/24`，到 `192.168.137.1` 的路由经过 `eth0`，但板端 HTTP 健康检查超时，尚未完成板端推理验证。Windows 防火墙当前配置为阻止入站；仍需确认或配置仅允许板端访问该端口的规则。
