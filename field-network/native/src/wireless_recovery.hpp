#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <vector>

#include "observation.hpp"
#include "process.hpp"
#include "runtime.hpp"

/** @brief 无线恢复依赖的命令、接口、会话及热点 DHCP 操作。 */
class WirelessOperations {
 public:
  virtual ~WirelessOperations() = default;
  virtual CommandResult Run(const std::vector<std::string>& arguments,
                            unsigned timeout_ms = 3000) = 0;
  virtual std::string ReadFile(const std::string& path,
                               size_t limit = 8192) = 0;
  virtual std::vector<std::string> InterfaceAddresses(
      const std::string& interface) = 0;
  virtual std::string ReadHotspotCredential() = 0;
  virtual bool SessionsIdle() = 0;
  virtual bool Ipv6Available() = 0;
  virtual bool HotspotDhcpRunning(const std::string& network) = 0;
  virtual bool StartHotspotDhcp(const std::vector<std::string>& arguments,
                                const std::string& network) = 0;
  virtual bool StopHotspotDhcp() = 0;
};

/**
 * @brief 协调 STA、热点、地址及转发隔离的恢复。
 * @details 自有地址与防火墙规则的记录用于重启恢复及延迟清理；操作前
 *          按实际会话状态判断是否需要延期。 Ownership records are accepted only
 *          for the current machine boot. Observing an identical address or rule never
 *          creates ownership; pending entries retain failed or deferred cleanup work.
 * @note Active and unknown sessions both defer destructive work. A prior sample
 *       cannot replace the fresh SessionsIdle check beside the actual operation.
 */
class WirelessRecovery {
 public:
  WirelessRecovery(WirelessOperations& operations, Clock& clock,
                   StateStorage& storage);

  /** @brief 根据当前采样推进无线恢复并持久化资源归属。 */
  std::string Recover(const Config& config, const Observation& sample,
                      int64_t now);
  /** @brief 停止热点并尝试清理服务拥有的资源；失败时返回 false。 */
  bool StopHotspot(const Config& config);
  /** @brief 重置策略和初始化状态，以便应用新配置。 */
  void ResetForConfiguration();
  void RestoreHealthy() { policy_.RestoreHealthy(); }
  Mode GetMode() const { return policy_.GetMode(); }

 private:
  struct OwnedAddress {
    std::string interface;
    std::string cidr;
    bool observed = true;
  };

  struct FirewallRule {
    std::string tool;
    std::string interface;
    std::string direction;
  };

  enum class IsolationStatus { kReady, kDeferred, kFailed };

  struct IsolationUpdate {
    IsolationStatus status = IsolationStatus::kReady;
    std::vector<FirewallRule> inserted;
  };

  enum class StationState { kConfirmed, kUnconfirmed, kDeferred, kFailed };

  struct StationOutcome {
    StationState state;
    std::string diagnostic;
  };

  CommandResult RunWifi(std::vector<std::string> arguments);
  std::string HotspotSubnet(const Config& config,
                            const std::string& interface = "");
  bool SubnetUsable(const std::string& cidr, const std::string& interface);
  IsolationUpdate EnsureIsolation(const std::string& interface);
  std::vector<std::string> FirewallArguments(const FirewallRule& rule,
                                             const std::string& operation);
  bool DeleteRules(const std::vector<FirewallRule>& rules);
  bool IsOwnedRule(const FirewallRule& rule) const;
  bool IsPendingRule(const FirewallRule& rule) const;
  void MarkPendingRules(const std::vector<FirewallRule>& rules);
  void ClearPendingRules(const std::string& interface);
  void ForgetRule(const FirewallRule& rule);
  bool CleanupPendingResources();
  bool HasObservedAddress(const Observation& sample);
  bool DeleteOwnedAddress();
  void RestoreOwnership();
  bool SaveOwnership();
  std::string SerializeOwnership() const;
  std::string StartHotspot(const Config& config);
  std::string ServiceHotspot(const Config& config, const Observation& sample);
  StationOutcome StartStation(const Config& config);

  WirelessOperations& operations_;
  Clock& clock_;
  StateStorage& storage_;
  Policy policy_;
  bool wifi_initialized_ = false;
  int64_t last_initialization_seconds_ = -10;
  int64_t last_hotspot_seconds_ = -15;
  int64_t last_service_seconds_ = -10;
  std::string boot_id_;
  // Owned entries were created by this service. Pending entries still require
  // cleanup attempts; dirty means the ownership record must be republished.
  std::optional<OwnedAddress> owned_address_;
  std::vector<FirewallRule> owned_rules_;
  std::vector<FirewallRule> pending_rules_;
  bool pending_address_cleanup_ = false;
  bool ownership_dirty_ = false;
};
