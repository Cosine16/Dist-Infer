# Dist-Infer

Dist-Infer 把独立的对话请求分配给多台运行模型的机器。客户端只需访问一个 HTTP 地址。每条请求由一个健康且有空闲槽位的实例完整执行。

## 从哪里开始

| 组件 | 职责 | 文档 |
| --- | --- | --- |
| Scheduler | 按模型排队、轮询选点、记录每次派发并提供 Vue 监视器 | [配置与接口](cluster-ctl/scheduler/README.md) |
| Node Manager | 管理模型文件、推理进程、节点注册与心跳 | [节点接入](node-serv/manager/README.md) |
| RK3566 | 板端应用、网络恢复与现场部署 | [板端工程](node-serv/AIoT-rk3566/README.md) |

## 本地运行

安装 Go 1.22 或更高版本。在本机启动兼容的推理服务，确认健康检查返回 `{"status":"ok"}`。按实际地址和模型别名调整[示例配置](cluster-ctl/scheduler/config.example.json)中的 `url`、`health_path` 和 `backend_model`。示例默认访问本机 8081 端口。

从仓库根目录启动调度器。

```sh
go run ./cluster-ctl/scheduler/cmd/scheduler -config ./cluster-ctl/scheduler/config.example.json
```

打开[监视器](http://127.0.0.1:8080/)确认实例可用。在另一个终端发送非流式请求，省略 `stream` 字段。

```sh
curl -i http://127.0.0.1:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"qwen3.5-0.8b-q8","messages":[{"role":"user","content":"Hello"}],"max_tokens":48}'
```

用响应头 `X-Request-ID` 查询 `GET /api/v1/monitor/requests/{id}`。跨进程关联日志时使用 `X-Trace-ID`。聊天和监控接口不要求管理令牌，请限制网络访问范围。

## 开发与分支

- `main` 是开发基线。按[贡献指南](CONTRIBUTING.md)提交独立改动并向主线发起 PR。
- `release` 用于已批准的发布。参阅 [Linux 部署与发布](docs/guides/linux-release.md)。
- `doc` 包含[离线演示与彩排说明](https://github.com/Cosine16/Dist-Infer/tree/doc/docs/presentation)，演示版本可能与主线不同。

从仓库根目录验证两个 Go 模块。实机测试需要另行配置受管节点。

```sh
go test -count=1 ./cluster-ctl/scheduler/... ./node-serv/manager/...
go vet ./cluster-ctl/scheduler/... ./node-serv/manager/...
```

[调度器 OpenAPI](docs/api/cluster.openapi.yaml) · [节点 OpenAPI](docs/api/manager.openapi.yaml) · [集群维护指南](docs/guides/cluster-maintainer.md)

## 许可证

Dist-Infer 的自有源代码采用 [Mozilla Public License 2.0](LICENSE)（SPDX `MPL-2.0`）。第三方代码和资源沿用各自的许可证与版权声明，包括 [Swagger UI](cluster-ctl/scheduler/internal/cluster/transport/web/dist/assets/docs/LICENSE) 和 Gradle Wrapper。外部模型权重按各自的许可使用。

> This Source Code Form is subject to the terms of the Mozilla Public
> License, v. 2.0. If a copy of the MPL was not distributed with this
> file, You can obtain one at https://mozilla.org/MPL/2.0/.
