#pragma once

#include <string>

#include "observation.hpp"
#include "runtime.hpp"
#include "ssh_supervisor.hpp"
#include "wired_recovery.hpp"
#include "wireless_recovery.hpp"

/** @brief 一次期望配置应用的结果和诊断。 */
struct ConfigurationUpdate {
  bool applied = false;
  std::string reason;
};

/** @brief 校验并协调期望配置的切换，维护最近成功应用的配置。 */
class ConfigurationCoordinator {
 public:
  ConfigurationCoordinator(StateStorage& storage, SshOperations& ssh,
                           WiredRecovery& wired, WirelessRecovery& wireless)
      : storage_(storage), ssh_(ssh), wired_(wired), wireless_(wireless) {}

  /** @brief 从已应用配置的序列化内容恢复进程内状态。 */
  void Restore(const std::string& applied_json);
  /**
   * @brief Applies a newer valid configuration only when SSH safety gates permit it.
   * @details The supplied observation is an early rejection, not proof that cleanup
   *          remains safe. A fresh session check is required before resource changes;
   *          recovery operations recheck again because sessions may appear mid-switch.
   */
  ConfigurationUpdate ApplyDesired(const std::string& desired_json,
                                   const Observation& observation);

  bool IsConfigured() const { return configured_; }
  const Config& GetConfig() const { return config_; }

 private:
  StateStorage& storage_;
  SshOperations& ssh_;
  WiredRecovery& wired_;
  WirelessRecovery& wireless_;
  Config config_;
  bool configured_ = false;
  std::string applied_json_;
};
