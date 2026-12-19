# 参与 Dist-Infer 开发

提交到 `main` 的改动按功能分开审查。先读工单、评论和阻塞关系，写下可重复的验收场景。涉及现场网络时先核对[项目背景](CONTEXT.md)和[现场 SSH 决策](docs/adr/0001-field-ssh-access.md)。

| 你要改什么 | 先看哪里 | 如何验证 |
| --- | --- | --- |
| 调度、拓扑、节点管理 | [集群导读](docs/guides/cluster-maintainer.md) | 从仓库根运行两个 Go 模块的测试和 vet，界面改动另跑 Vue 验证 |
| 板端网络恢复 | [Native 导读](docs/guides/native-maintainer.md) | 分开记录主机测试、交叉编译、实板结果 |
| Android 应用和配置 | [Gradle 工程](node-serv/AIoT-rk3566/README.md) | 使用根 Wrapper，核对配置兼容性和 APK |
| Linux 分发 | [构建与发布](docs/guides/linux-release.md) | 分别记录本地打包、安装和冒烟测试，发布需单独授权 |

## 从工单到合并

1. 在 [GitHub Issues](https://github.com/Cosine16/Dist-Infer/issues) 查看阻塞项。即使标有 `ready-for-agent`，也先确认上游已完成。需求不清时记录待决项。
2. 以当前主线为基准，按可独立验证的行为提交。重构与功能分开，避免带入另一个工作目录的本地配置。
3. 阅读[编码与注释指南](docs/standards/README.md)。指南使用中文，代码注释使用英文。优先解释取消、所有权、超时和权限边界。
4. PR 写明可观察变化、验证命令、环境、结果、未覆盖场景和回退方式。接口变化同步更新对应文档和测试。检查差异中没有令牌、私钥、模型权重或用户输入。
