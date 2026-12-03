#pragma once

#include <sys/types.h>

#include <string>
#include <vector>

/** @brief 外部命令的退出码和捕获输出；默认退出码表示未成功执行。 */
struct CommandResult {
  int code = -1;
  std::string output;
};

enum class ChildState { kRunning, kExited, kError };

// Narrow deterministic seam for ownership and stop-failure tests.
class ChildProcessStopper {
 public:
  virtual ~ChildProcessStopper() = default;
  virtual bool Stop(pid_t pid) noexcept = 0;
};

/** @brief 独占子进程的生命周期，支持轮询、等待和停止。 */
class ChildProcess {
 public:
  ChildProcess() noexcept = default;
  explicit ChildProcess(pid_t pid) noexcept;
  ChildProcess(pid_t pid, ChildProcessStopper& stopper) noexcept;
  ~ChildProcess() noexcept;

  ChildProcess(const ChildProcess&) = delete;
  ChildProcess& operator=(const ChildProcess&) = delete;
  ChildProcess(ChildProcess&& other) noexcept;
  ChildProcess& operator=(ChildProcess&& other) = delete;

  // On failure, both the current child and replacement retain their owners.
  bool ReplaceWith(ChildProcess&& replacement) noexcept;

  pid_t Get() const noexcept { return pid_; }
  bool IsOwned() const noexcept { return pid_ > 0; }
  ChildState Poll() noexcept;
  bool Wait() noexcept;
  bool Stop() noexcept;
  int ExitCode() const noexcept;

 private:
  void Clear() noexcept;

  pid_t pid_ = -1;
  int wait_status_ = 0;
  bool wait_status_valid_ = false;
  ChildProcessStopper* stopper_ = nullptr;
};

// Command children own a process group. DHCP children use ChildProcess
// directly.
/** @brief 停止命令子进程及其进程组。 */
void StopCommandProcessGroup(ChildProcess& child) noexcept;
/** @brief 按参数数组执行命令并在超时后结束，返回退出码与输出。 */
CommandResult RunCommand(const std::vector<std::string>& arguments,
                         unsigned timeout_ms = 3000);
