#pragma once

#include <cstdint>
#include <string>

#include "observation.hpp"
#include "process.hpp"
#include "runtime.hpp"

struct SshObservation {
  bool listener = false;
  Sessions sessions = Sessions::kIdle;
  std::string local_addresses;
};

class SshOperations {
 public:
  virtual ~SshOperations() = default;
  virtual SshObservation Observe() = 0;
  virtual bool SessionsIdle() = 0;
  virtual CommandResult ReadInitServiceState() = 0;
  virtual CommandResult RequestInitServiceStart() = 0;
};

class SshSupervisor {
 public:
  explicit SshSupervisor(SshOperations& operations) : operations_(operations) {}

  SshObservation Observe() { return operations_.Observe(); }
  std::string Recover(bool configured, int64_t now,
                      const SshObservation& observation);

 private:
  SshOperations& operations_;
  int64_t last_recovery_seconds_ = -60;
};
