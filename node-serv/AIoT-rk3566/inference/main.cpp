// This C++ entry point is specific to the Android arm64 b13377 release.
int llama_server(int argc, char **argv);

int main() {
    char args[][32] = {
        "rk-infer", "--host", "127.0.0.1", "--port", "18081",
        "-m", "qwen05.gguf", "--alias", "qwen05", "-np", "1",
        "-t", "4", "-c", "512", "-b", "64", "-ub", "64", "-ngl", "0",
        "--no-webui"
    };
    constexpr int count = sizeof(args) / sizeof(args[0]);
    char *argv[count + 1] = {};
    for (int i = 0; i < count; ++i) {
        argv[i] = args[i];
    }
    return llama_server(count, argv);
}
