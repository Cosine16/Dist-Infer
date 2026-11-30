#include "ssh_supervisor.hpp"

#include "network_utils.hpp"

std::string SshSupervisor::Recover(bool configured, int64_t now,
                                   const SshObservation& observation) {
  if (!configured || observation.listener ||
      now - last_recovery_seconds_ < 60) {
    return {};
  }
  last_recovery_seconds_ = now;
  CommandResult state = operations_.ReadInitServiceState();
  if (!CommandSucceeded(state) ||
      state.output.find("stopped") == std::string::npos ||
      !operations_.SessionsIdle()) {
    return "sshd listener missing; awaiting init";
  }
  return CommandSucceeded(operations_.RequestInitServiceStart())
             ? "sshd init start requested"
             : "sshd init start failed";
}
