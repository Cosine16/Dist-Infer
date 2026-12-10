#include "wired_recovery.hpp"

#include "network_utils.hpp"

namespace {
const std::string kIpCommand = "/system/bin/ip";
}

std::string WiredRecovery::StartEthernet(const Config& config) {
  if (!effects_.EthernetInterfaceExists(config.ethernet_interface) ||
      !effects_.SessionsIdle()) {
    return "ethernet bring-up deferred";
  }
  // Android EthernetTracker owns DHCP when link is raised. Never run a second
  // client.
  return CommandSucceeded(effects_.Run({kIpCommand, "link", "set", "dev",
                                        config.ethernet_interface, "up"}))
             ? "ethernet requested"
             : "ethernet bring-up failed";
}

std::string WiredRecovery::AssignFallback(const Config& config) {
  Prefix prefix;
  ParsePrefix(config.fallback_cidr, prefix);
  CommandResult routes =
      effects_.Run({kIpCommand, "-4", "route", "show", "table", "all"});
  if (!SubnetAvailable(prefix, routes, config.ethernet_interface)) {
    return "wired subnet conflict or route inventory unavailable";
  }
  CommandResult probe =
      effects_.Run({"/system/bin/busybox", "arping", "-D", "-c", "3", "-w", "4",
                    "-I", config.ethernet_interface, Ipv4String(prefix.ip)},
                   5500);
  if (probe.code != 0 || probe.output.find("Received 0") == std::string::npos) {
    return "wired address conflict or probe unavailable";
  }
  if (!effects_.SessionsIdle() ||
      !effects_.InterfaceAddresses(config.ethernet_interface).empty() ||
      effects_.ReadFile("/sys/class/net/" + config.ethernet_interface +
                        "/carrier")
              .rfind("1", 0) != 0) {
    return "wired assignment deferred";
  }
  return CommandSucceeded(
             effects_.Run({kIpCommand, "addr", "add", config.fallback_cidr,
                           "dev", config.ethernet_interface}))
             ? "wired fallback assigned"
             : "wired assignment failed";
}

std::string WiredRecovery::Recover(const Config& config,
                                   const Observation& sample, int64_t now) {
  std::string reason;
  if (sample.sessions == Sessions::kIdle &&
      now - last_initialization_seconds_ >= 10) {
    last_initialization_seconds_ = now;
    if (!ethernet_initialized_) {
      reason = StartEthernet(config);
      ethernet_initialized_ = reason == "ethernet requested";
    }
  }
  Sample wired_sample = sample;
  wired_sample.ready = sample.carrier;
  Decision decision = wired_policy_.Step(now, config, wired_sample);
  std::string lease_note = lease_.Tick(config, sample, effects_);
  if (!lease_note.empty()) reason = lease_note;
  if (!sample.carrier) wired_policy_ = Policy{};
  if (decision.assign_fallback && now - last_fallback_seconds_ >= 30) {
    last_fallback_seconds_ = now;
    reason = AssignFallback(config);
  }
  return reason;
}

bool WiredRecovery::Release(const Config& config) {
  return lease_.Release(config, effects_);
}

bool WiredRecovery::RemoveFallback(const Config& config) {
  if (!effects_.SessionsIdle()) return false;
  return effects_
             .Run({kIpCommand, "addr", "del", config.fallback_cidr, "dev",
                   config.ethernet_interface})
             .code == 0;
}

void WiredRecovery::ResetForConfiguration() {
  ethernet_initialized_ = false;
  wired_policy_ = Policy{};
}
