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

/**
 * @brief Owns one child process and attempts to stop and reap it on destruction.
 * @details A ChildProcessStopper reference is non-owning and must outlive the child.
 *          Destruction cannot report stop/reap failure to the caller, so explicit
 *          Stop is required when the caller must handle that failure.
 */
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

  /**
   * @brief Stops the current child before taking ownership of replacement.
   * @details Failure leaves both objects owning their original children. Success
   *          transfers the replacement state and leaves replacement unowned.
   */
  bool ReplaceWith(ChildProcess&& replacement) noexcept;

  pid_t Get() const noexcept { return pid_; }
  bool IsOwned() const noexcept { return pid_ > 0; }
  /** @brief Reaps an exited child and releases ownership; an error may retain it. */
  ChildState Poll() noexcept;
  /** @brief Waits for the owned child and records a normal exit status when available. */
  bool Wait() noexcept;
  /** @brief Stops and reaps the child; false means ownership or the process may remain. */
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
/**
 * @brief Best-effort kill of the command process group followed by a child wait.
 * @details Command children own a process group; DHCP children deliberately use
 *          ChildProcess directly instead of this helper. Errors are not reported.
 */
void StopCommandProcessGroup(ChildProcess& child) noexcept;
/**
 * @brief Runs one argv command with a millisecond deadline and a 512 KiB output cap.
 * @details Timeout or excess output stops the process group. The default negative
 *          exit code denotes launch, execution, timeout, or output failure.
 */
CommandResult RunCommand(const std::vector<std::string>& arguments,
                         unsigned timeout_ms = 3000);
