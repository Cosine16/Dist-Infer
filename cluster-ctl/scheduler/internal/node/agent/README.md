# Node Agent

预留给整机身份、能力和本机服务实例状态上报。当前没有独立 Agent 进程；服务调度直接调用已运行的推理实例，不启动或接管实例。RK3566 的联网和 SSH 恢复仍由 [现场通信组件](../../../../../node-serv/AIoT-rk3566/field-network/INTERFACES.md) 负责。
