#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "process.hpp"

/** @brief 提供供恢复策略计时使用的秒数。 */
class Clock {
 public:
  virtual ~Clock() = default;
  /** @brief 返回用于计算时间间隔的秒数。 */
  virtual int64_t SecondsNow() = 0;
};

/** @brief 执行参数数组表示的外部命令，供平台和工作流注入。 */
class CommandRunner {
 public:
  virtual ~CommandRunner() = default;
  /**
   * @brief 执行外部程序，收集其输出。
   * @param arguments 程序路径及其参数，按 argv 顺序传递。
   * @param timeout_ms 允许执行的时间，单位为毫秒。
   * @return 命令退出码和捕获的输出；执行失败或超时可能返回负退出码。
   */
  virtual CommandResult Run(const std::vector<std::string>& arguments,
                            unsigned timeout_ms = 3000) = 0;
};

/** @brief 状态文件读写接口；写入操作通过原子替换发布内容。 */
class StateStorage {
 public:
  virtual ~StateStorage() = default;
  /** @brief 读取最多 limit 字节；读取失败或超过限制时返回空字符串。 */
  virtual std::string ReadFile(const std::string& path,
                               size_t limit = 8192) = 0;
  /**
   * @brief Publishes contents by atomic replacement and reports whether it succeeded.
   * @details Atomic visibility does not fsync the parent directory or guarantee
   *          durability across sudden power loss.
   */
  virtual bool WriteAtomically(const std::string& path,
                               const std::string& contents) = 0;
  virtual void RemoveFile(const std::string& path) = 0;
};

/**
 * @brief Uses monotonic seconds so wall-clock adjustments cannot change recovery timeouts.
 * @details The value has no epoch meaning and is only comparable with readings from
 *          the same clock. Suspend semantics remain those of the platform clock.
 */
class MonotonicClock final : public Clock {
 public:
  int64_t SecondsNow() override;
};

/** @brief 使用子进程执行命令的实现。 */
class ProcessCommandRunner final : public CommandRunner {
 public:
  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned timeout_ms = 3000) override;
};

/** @brief 使用 POSIX 文件操作和临时文件提交状态。 */
class PosixStateStorage final : public StateStorage {
 public:
  std::string ReadFile(const std::string& path, size_t limit = 8192) override;
  bool WriteAtomically(const std::string& path,
                       const std::string& contents) override;
  void RemoveFile(const std::string& path) override;
};
