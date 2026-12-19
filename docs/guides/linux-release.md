# 阿里云 ECS：安装、启动和发布 Dist Infer

支持 Linux x86_64 和 arm64。用普通用户运行，需 Bash 4.3+、coreutils 和 flock；curl 安装还需要 curl、tar、gzip。程序包含 Scheduler、Vue 监视器、离线 Swagger UI 和 Manager。**不包含模型、llmfit 或 llama.cpp**。首次启动无需访问外网；在节点的「环境设置」中安装推理依赖时需要访问 GitHub，或按 [Manager 指南](../../node-serv/manager/README.md) 预装。CPU/GPU 库及 glibc 要求取决于对应推理后端。

## GitHub Packages 私有安装

在 GitHub 生成有 read:packages 权限的 classic PAT，账号必须能读取该包。密码提示处输入令牌，不要写入仓库或命令历史。仅将 @cosine16 作用域指向 GitHub。

```bash
npm login --scope=@cosine16 --registry=https://npm.pkg.github.com --auth-type=legacy
npm install -g --prefix "$HOME/.local" @cosine16/dist-infer
```

升级使用 `npm install -g --prefix "$HOME/.local" @cosine16/dist-infer@latest`。先停止服务，再用 `npm uninstall -g --prefix "$HOME/.local" @cosine16/dist-infer` 卸载，保留模型和配置。

离线安装可复制构建生成的 dist-infer.tgz，执行 `npm install -g --prefix "$HOME/.local" ./dist-infer.tgz`。私有 Release 不能匿名 curl 下载，可使用已登录的 gh release download 指定版本下载。npm 包含两个架构的原生程序，无需在 ECS 编译。

## 同机启动

```bash
export PATH="$HOME/.local/bin:$PATH"
dist-infer version
dist-infer up
```

这是前台进程。首次会生成三个独立令牌，创建并注册本地节点。默认目录为 `$HOME/.local/share/dist-infer`（优先 DIST_INFER_HOME、其次 XDG_DATA_HOME/dist-infer）。升级前停止进程，备份整个数据目录；不要把目录放到安装路径中。另开一个服务器终端读取启动时显示的 admin.token，勿分享或写到日志。

本机执行 `ssh -N -L 18080:127.0.0.1:8080 用户名@ECS地址`，访问 <http://127.0.0.1:18080/>，选中节点 → 节点管理 → 输入管理员令牌。节点刚启动时如未出现，等一次心跳。无需对公网开放 8080、9000、8787 或模型端口。推理接口不使用管理令牌保护，不要直接对公网监听。

- [集群管理文档](http://127.0.0.1:18080/docs/) 和 [节点直连文档](http://127.0.0.1:18080/docs/#manager) 同源只读，不发送试调请求；原始契约为 `GET /docs/cluster.openapi.yaml` 和 `GET /docs/manager.openapi.yaml`。节点契约中的相对地址指向 Manager，不是 Scheduler。
- 现有 `GET /api/v1/monitor/status` 与 `POST /v1/chat/completions` 见 [Scheduler 指南](../../cluster-ctl/scheduler/README.md)，不属于两份管理契约。
- 需要分机时分别执行 `dist-infer scheduler -config /path/to/scheduler.json` 和 `dist-infer manager init|join|serve`（每次一个子命令），令牌、TLS 和目录参数见 [Manager 指南](../../node-serv/manager/README.md)。不要在同一目录同时运行 up 和独立 Manager。

## 构建和发布

从仓库根目录运行（Python 3.10+、Go 1.22+、Node 22.12+ 与 npm）：

```bash
python3 scripts/release/build.py v0.1.0
# 在空闲的 Linux 测试机上
bash scripts/release/smoke.sh
```

[构建脚本](../../scripts/release/build.py) 先安装锁定的前端依赖，执行类型检查、测试和 Vite 构建，把 [两份契约](../api/) 与 Swagger UI 复制到嵌入目录；再运行 Go 测试并交叉编译。修改契约后也需要重新构建前端。在根目录 dist 中生成两个分架构 tar.gz、通用 dist-infer.tgz、install.sh 和 SHA256SUMS。仅发布这五个文件，目录可能包含其他项目产物。

[GitHub Actions](../../.github/workflows/dist-infer.yml) 手动执行仅构建测试。推送 npm-v0.1.0 形式的标签会在私有仓库中使用 GITHUB_TOKEN 发布到 GitHub Packages，验证可见性并重新安装该版本。推送 v0.1.0 形式的标签则只创建 GitHub Release。每次发布使用新版本，不要重用标签。不会发布到公共 npm。
