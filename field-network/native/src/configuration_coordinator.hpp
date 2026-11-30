#pragma once

#include <string>

#include "observation.hpp"
#include "runtime.hpp"
#include "ssh_supervisor.hpp"
#include "wired_recovery.hpp"
#include "wireless_recovery.hpp"

struct ConfigurationUpdate {
  bool applied = false;
  std::string reason;
};

class ConfigurationCoordinator {
 public:
  ConfigurationCoordinator(StateStorage& storage, SshOperations& ssh,
                           WiredRecovery& wired, WirelessRecovery& wireless)
      : storage_(storage), ssh_(ssh), wired_(wired), wireless_(wireless) {}

  void Restore(const std::string& applied_json);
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
