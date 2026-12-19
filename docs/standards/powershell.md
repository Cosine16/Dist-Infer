# PowerShell 注释约定

适用于 Native 构建、发布、诊断入口和 cluster 推理实验入口。不同脚本可能有不同兼容版本，以脚本声明和现有构建约束为准，不制定全仓统一版本。

## 操作入口使用 Comment-Based Help

用户或维护者直接执行的脚本，以及明确支持的公开模块命令，应提供英文 Comment-Based Help：

- `.SYNOPSIS`：一句话说明操作结果。
- `.DESCRIPTION`：使用前提、目标和重要边界。
- `.PARAMETER`：每个公开参数的含义、格式和必要约束。
- `.EXAMPLE`：可从模块根目录执行的最小例子，使用占位符而不是秘密或本机绝对路径。
- `.OUTPUTS`：调用者能观察到的结果或发布物（适用时）。
- `.NOTES`：覆盖限制、文件写入、编译数据库更新、设备副作用或验证边界（适用时）。

帮助应说明实际副作用，例如写哪个逻辑输出区域、是否更新编译数据库、是否拒绝覆盖、是否需要 NDK/SDK 或符号包。详细发布政策仍由发布文档维护，帮助只保留操作者需要的摘要和链接。

## 函数与实现注释

内部辅助函数不强制套完整帮助模板。只在以下位置写短注释：

- 安全解压、路径规范化、Build ID 匹配等信任边界。
- 成对发布、回滚和部分完成的失败语义。
- 进程、句柄、临时目录或发布物的所有权与清理责任。
- 非显然正则、字节解析和外部工具输出假设。

不要给每个文件存在检查、变量赋值或标准 cmdlet 加同义注释，也不要为所有内部函数制造空泛的 `.SYNOPSIS`。

## 验证

- 对每个修改的操作入口运行对应 `Get-Help -Full`，检查用途、参数、示例、输出和副作用确实可见。
- 运行现有自包含 PowerShell 回归；没有 Pester 不等于没有测试，也不为此引入新框架。
- 未运行真实 NDK、模型或设备时，只声称帮助与主机回归通过。
- 示例中的路径、账号、模型哈希和设备地址必须是非敏感占位符。

## 官方参考

- [about_Comments](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_comments?view=powershell-7.5)：行注释、块注释和语法边界。
- [about_Comment_Based_Help](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_comment_based_help?view=powershell-7.5)：脚本与函数帮助的位置和主题。

链接使用版本化视图；实现时应按入口实际兼容版本调整，而不是因为示例使用较新文档就提升脚本要求。
