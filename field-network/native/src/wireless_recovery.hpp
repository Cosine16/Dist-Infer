#pragma once

#include <cstdint>
#include <optional>
#include <string>
#include <vector>

#include "observation.hpp"
#include "process.hpp"
#include "runtime.hpp"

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

class WirelessRecovery {
 public:
  WirelessRecovery(WirelessOperations& operations, Clock& clock,
                   StateStorage& storage);

  std::string Recover(const Config& config, const Observation& sample,
                      int64_t now);
  bool StopHotspot(const Config& config);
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
  std::optional<OwnedAddress> owned_address_;
  std::vector<FirewallRule> owned_rules_;
  std::vector<FirewallRule> pending_rules_;
  bool pending_address_cleanup_ = false;
  bool ownership_dirty_ = false;
};
