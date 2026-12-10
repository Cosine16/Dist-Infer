#include "process.hpp"

#include <fcntl.h>
#include <poll.h>
#include <sys/wait.h>
#include <unistd.h>

#include <cerrno>
#include <chrono>
#include <csignal>
#include <utility>

#include "resources.hpp"

namespace {
constexpr size_t kOutputLimit = 524288;

using Tick = std::chrono::steady_clock::time_point;
Tick TicksNow() { return std::chrono::steady_clock::now(); }

[[noreturn]] void ExecutePrepared(char* const argv[]) noexcept {
  execv(argv[0], argv);
  _exit(127);
}

bool DrainOutput(int descriptor, CommandResult* result) {
  char buffer[4096];
  for (;;) {
    ssize_t count = read(descriptor, buffer, sizeof(buffer));
    if (count <= 0) return true;
    if (result->output.size() + static_cast<size_t>(count) > kOutputLimit)
      return false;
    result->output.append(buffer, static_cast<size_t>(count));
  }
}
}  // namespace

ChildProcess::ChildProcess(pid_t pid) noexcept : pid_(pid > 0 ? pid : -1) {}

ChildProcess::ChildProcess(pid_t pid, ChildProcessStopper& stopper) noexcept
    : pid_(pid > 0 ? pid : -1), stopper_(&stopper) {}

ChildProcess::~ChildProcess() noexcept {
  if (Stop()) return;
  constexpr char kDiagnostic[] =
      "field-networkd: failed to stop or reap an owned child; process may "
      "remain\n";
  (void)write(STDERR_FILENO, kDiagnostic, sizeof(kDiagnostic) - 1);
}

ChildProcess::ChildProcess(ChildProcess&& other) noexcept
    : pid_(other.pid_),
      wait_status_(other.wait_status_),
      wait_status_valid_(other.wait_status_valid_),
      stopper_(other.stopper_) {
  other.Clear();
}

bool ChildProcess::ReplaceWith(ChildProcess&& replacement) noexcept {
  if (this == &replacement) return true;
  if (!Stop()) return false;
  pid_ = replacement.pid_;
  wait_status_ = replacement.wait_status_;
  wait_status_valid_ = replacement.wait_status_valid_;
  stopper_ = replacement.stopper_;
  replacement.Clear();
  return true;
}

void ChildProcess::Clear() noexcept {
  pid_ = -1;
  wait_status_ = 0;
  wait_status_valid_ = false;
  stopper_ = nullptr;
}

ChildState ChildProcess::Poll() noexcept {
  if (pid_ <= 0) return ChildState::kExited;
  for (;;) {
    int status = 0;
    pid_t result = waitpid(pid_, &status, WNOHANG);
    if (result == 0) return ChildState::kRunning;
    if (result == pid_) {
      wait_status_ = status;
      wait_status_valid_ = true;
      pid_ = -1;
      return ChildState::kExited;
    }
    if (result < 0 && errno == EINTR) continue;
    if (result < 0 && errno == ECHILD) {
      Clear();
      return ChildState::kExited;
    }
    return ChildState::kError;
  }
}

bool ChildProcess::Wait() noexcept {
  if (pid_ <= 0) return wait_status_valid_;
  for (;;) {
    int status = 0;
    pid_t result = waitpid(pid_, &status, 0);
    if (result == pid_) {
      wait_status_ = status;
      wait_status_valid_ = true;
      pid_ = -1;
      return true;
    }
    if (result < 0 && errno == EINTR) continue;
    if (result < 0 && errno == ECHILD) Clear();
    return false;
  }
}

bool ChildProcess::Stop() noexcept {
  if (pid_ <= 0) return true;
  if (stopper_) {
    if (!stopper_->Stop(pid_)) return false;
    Clear();
    return true;
  }
  ChildState state = Poll();
  if (state == ChildState::kError) return false;
  if (pid_ <= 0) return true;
  if (kill(pid_, SIGKILL) != 0 && errno != ESRCH) return false;
  return Wait();
}

int ChildProcess::ExitCode() const noexcept {
  return wait_status_valid_ && WIFEXITED(wait_status_)
             ? WEXITSTATUS(wait_status_)
             : -1;
}

void StopCommandProcessGroup(ChildProcess& child) noexcept {
  pid_t pid = child.Get();
  if (pid > 0) {
    kill(-pid, SIGKILL);
    kill(pid, SIGKILL);
  }
  child.Wait();
}

CommandResult RunCommand(const std::vector<std::string>& arguments,
                         unsigned timeout_ms) {
  if (arguments.empty()) return {};

  std::vector<char*> argv;
  argv.reserve(arguments.size() + 1);
  for (const std::string& argument : arguments) {
    argv.push_back(const_cast<char*>(argument.c_str()));
  }
  argv.push_back(nullptr);

  int descriptors[2];
  if (pipe2(descriptors, O_CLOEXEC) != 0) return {};
  UniqueFd output(descriptors[0]);
  UniqueFd input(descriptors[1]);

  pid_t pid = fork();
  if (pid == 0) {
    setpgid(0, 0);
    output.Reset();
    dup2(input.Get(), STDOUT_FILENO);
    dup2(input.Get(), STDERR_FILENO);
    input.Reset();
    ExecutePrepared(argv.data());
  }
  input.Reset();
  if (pid < 0) return {};

  ChildProcess child(pid);
  setpgid(pid, pid);
  fcntl(output.Get(), F_SETFL, O_NONBLOCK);
  Tick deadline = TicksNow() + std::chrono::milliseconds(timeout_ms);
  CommandResult result;
  for (;;) {
    char buffer[4096];
    ssize_t count = read(output.Get(), buffer, sizeof(buffer));
    if (TicksNow() >= deadline ||
        (count > 0 &&
         result.output.size() + static_cast<size_t>(count) > kOutputLimit)) {
      StopCommandProcessGroup(child);
      break;
    }
    if (count > 0) {
      result.output.append(buffer, static_cast<size_t>(count));
      continue;
    }
    ChildState state = child.Poll();
    if (state == ChildState::kExited) {
      if (DrainOutput(output.Get(), &result)) result.code = child.ExitCode();
      break;
    }
    if (state == ChildState::kError) break;
    pollfd descriptor{output.Get(), POLLIN, 0};
    poll(&descriptor, 1, 30);
  }
  return result;
}
