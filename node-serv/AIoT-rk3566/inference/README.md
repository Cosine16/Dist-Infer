# RK3566 Android 推理入口

在仓库根目录用 PowerShell 构建。需要 Python 3、ANDROID_HOME 下的 NDK r28c 和 [b13377 Android ARM64 压缩包](https://github.com/ggml-org/llama.cpp/releases/download/b13377/llama-b13377-bin-android-arm64.tar.gz)，保存为 .cache/android13377.tar.gz。入口使用该版本的内部 C++ 符号，升级时必须重新验证，不混用其他版本的库。

```powershell
if ((Get-FileHash .cache/android13377.tar.gz).Hash -ne '7206ac3abfcfee7302ad19cc10c04cdcfc52c85bae93714c6ed9cc1b2746b6af') { throw 'Archive mismatch' }
$bin="$env:ANDROID_HOME/ndk/28.2.13676358/toolchains/llvm/prebuilt/windows-x86_64/bin"
python -c "import tarfile,pathlib; t=tarfile.open('.cache/android13377.tar.gz'); pathlib.Path('.cache/libllama-server-impl.so').write_bytes(t.extractfile('llama-b13377/libllama-server-impl.so').read())"
& "$bin/clang++.exe" --target=aarch64-linux-android30 -std=c++17 -O2 -nostdlib++ node-serv/AIoT-rk3566/inference/main.cpp .cache/libllama-server-impl.so -o .cache/rk-infer
```

将 .cache/rk-infer 与压缩包同一层的全部动态库、Qwen2.5-0.5B-Instruct Q4_K_M 模型 qwen05.gguf 放进 Android 的 /data/local/tmp/qwen13377。用 Android shell 启动：

```sh
cd /data/local/tmp/qwen13377
chmod 755 rk-infer
LD_LIBRARY_PATH=. ./rk-infer
```

仅供调试，前台运行，Ctrl+C 停止。仅监听板端回环，单槽、512 token 上下文。主机通过 SSH 本地转发 -L 18081:127.0.0.1:18081 访问；不直接暴露无鉴权端口。

```sh
curl http://127.0.0.1:18081/health
curl -H "Content-Type: application/json" -d '{"model":"qwen05","messages":[{"role":"user","content":"中国首都是哪里？"}],"max_tokens":16}' http://127.0.0.1:18081/v1/chat/completions
```

按[调度器配置](../../../cluster-ctl/scheduler/README.md)映射 backend_model 为 qwen05，容量为 1。使用非流式 HTTP JSON，不使用 ggml RPC 或 gRPC。
