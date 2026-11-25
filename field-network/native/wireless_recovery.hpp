#pragma once

#include <cstdint>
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
  WirelessRecovery(WirelessOperations& operations, Clock& clock)
      : operations_(operations), clock_(clock) {}

  std::string Recover(const Config& config, const Observation& sample,
                      int64_t now);
  bool StopHotspot(const Config& config);
  void ResetForConfiguration();
  void RestoreHealthy() { policy_.RestoreHealthy(); }
  Mode GetMode() const { return policy_.GetMode(); }

 private:
  CommandResult RunWifi(std::vector<std::string> arguments);
  std::string HotspotSubnet(const Config& config,
                            const std::string& interface = "");
  bool ForwardGuard(const std::string& interface, bool enable);
  std::string StartHotspot(const Config& config);
  std::string ServiceHotspot(const Config& config, const Observation& sample);
  std::string StartStation(const Config& config);

  WirelessOperations& operations_;
  Clock& clock_;
  Policy policy_;
  bool wifi_initialized_ = false;
  int64_t last_initialization_seconds_ = -10;
  int64_t last_hotspot_seconds_ = -15;
  int64_t last_service_seconds_ = -10;
};
