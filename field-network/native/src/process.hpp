#pragma once

#include <sys/types.h>

#include <string>
#include <vector>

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
void StopCommandProcessGroup(ChildProcess& child) noexcept;
CommandResult RunCommand(const std::vector<std::string>& arguments,
                         unsigned timeout_ms = 3000);
