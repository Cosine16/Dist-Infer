#pragma once

#include <cstdint>
#include <string>

#include "lease.hpp"

class WiredRecovery {
 public:
  explicit WiredRecovery(WiredLeaseEffects& effects) : effects_(effects) {}

  std::string Recover(const Config& config, const Observation& sample,
                      int64_t now);
  bool Release(const Config& config);
  bool RemoveFallback(const Config& config);
  void ResetForConfiguration();

 private:
  std::string StartEthernet(const Config& config);
  std::string AssignFallback(const Config& config);

  WiredLeaseEffects& effects_;
  WiredLease lease_;
  Policy wired_policy_;
  bool ethernet_initialized_ = false;
  int64_t last_initialization_seconds_ = -10;
  int64_t last_fallback_seconds_ = -30;
};
