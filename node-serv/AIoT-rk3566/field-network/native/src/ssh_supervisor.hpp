#pragma once

#include <cstdint>
#include <string>

#include "observation.hpp"
#include "process.hpp"
#include "runtime.hpp"

/** @brief SSH 监听、会话状态和本地会话地址的采样。 */
struct SshObservation {
  bool listener = false;
  Sessions sessions = Sessions::kIdle;
  std::string local_addresses;
};

/** @brief SSH 采样与 Android init 服务控制所需的操作接口。 */
class SshOperations {
 public:
  virtual ~SshOperations() = default;
  /** @brief Returns current SSH evidence; unclassified connections are unknown, not idle. */
  virtual SshObservation Observe() = 0;
  /**
   * @brief Reobserves sessions immediately before a potentially disruptive operation.
   * @return True only for confirmed idle; active, unknown, and read failures return false.
   * @see Sessions for the shared fail-closed contract and regression evidence.
   */
  virtual bool SessionsIdle() = 0;
  virtual CommandResult ReadInitServiceState() = 0;
  virtual CommandResult RequestInitServiceStart() = 0;
};

/** @brief 检查 SSH 状态并在需要时请求恢复服务。 */
class SshSupervisor {
 public:
  explicit SshSupervisor(SshOperations& operations) : operations_(operations) {}

  SshObservation Observe() { return operations_.Observe(); }
  /** @brief 执行一轮恢复检查；非空返回值是诊断信息。 */
  std::string Recover(bool configured, int64_t now,
                      const SshObservation& observation);

 private:
  SshOperations& operations_;
  int64_t last_recovery_seconds_ = -60;
};
