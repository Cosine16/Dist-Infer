#include "lease.hpp"

#include <sstream>

#include "lease_data.hpp"
#include "network_utils.hpp"

namespace {
const std::string kOfferPath = std::string(kStateDirectory) + "wired.offer";
const std::string kOwnedPath = std::string(kStateDirectory) + "wired.owned";
const std::string kIpCommand = "/system/bin/ip";
constexpr char kRouteMetric[] = "42700";
constexpr char kRouteProtocol[] = "186";

bool HasTokenPair(const std::string& line, const std::string& first,
                  const std::string& second) {
  std::istringstream input(line);
  std::string previous;
  std::string current;
  while (input >> current) {
    if (previous == first && current == second) return true;
    previous = current;
  }
  return false;
}

bool HasAddress(WiredLeaseEffects& effects, const std::string& interface,
                const std::string& cidr) {
  CommandResult result =
      effects.Run({kIpCommand, "-o", "-4", "addr", "show", "dev", interface});
  return result.code == 0 && HasTokenPair(result.output, "inet", cidr);
}

bool HasRoute(WiredLeaseEffects& effects, const Lease& lease) {
  CommandResult result =
      effects.Run({kIpCommand,
         "-4", "route", "show", "table", "main",
                   "default", "dev", lease.interface});
  std::istringstream lines(result.output);
  std::string line;
  while (result.code == 0 && std::getline(lines, line)) {
    if (HasTokenPair(line, "via", lease.router)) return true;
  }
  return false;
}
}  // namespace

bool WiredLease::Clean(const Config& config, WiredLeaseEffects& effects) {
  Lease old;
  if (!old.Read(effects.ReadFile(kOwnedPath))) return true;
  if (old.interface != config.ethernet_interface || !effects.SessionsIdle())
    return false;
  if (!old.router.empty()) {
    effects.Run({kIpCommand, "route", "del", "default", "via", old.router,
                 "dev", old.interface, "proto", kRouteProtocol, "metric",
                 kRouteMetric});
  }
  if (!old.cidr.empty() && HasAddress(effects, old.interface, old.cidr)) {
    if (!effects.SessionsIdle()) return false;
    if (effects.Run({kIpCommand, "addr", "del", old.cidr, "dev", old.interface})
            .code != 0) {
      return false;
    }
  }
  effects.RemoveFile(kOwnedPath);
  return true;
}

bool WiredLease::Release(const Config& config, WiredLeaseEffects& effects) {
  if (!effects.SessionsIdle()) return false;
  if (effects.HasDhcpClient() && !effects.StopDhcpClient()) return false;
  effects.RemoveFile(kOfferPath);
  return Clean(config, effects);
}

std::string WiredLease::Tick(const Config& config, const Observation& sample,
                             WiredLeaseEffects& effects) {
  if (!sample.carrier) {
    if ((effects.HasDhcpClient() || !effects.ReadFile(kOwnedPath).empty()) &&
        sample.sessions == Sessions::kIdle) {
      Release(config, effects);
    }
    return {};
  }
  if (effects.HasDhcpClient() && effects.DhcpClientExited()) {
    // The effects adapter reaps the child and clears its ownership.
  }
  if (!effects.HasDhcpClient() &&
      effects.SecondsNow() - last_start_seconds_ >= 15 &&
      sample.sessions == Sessions::kIdle) {
    last_start_seconds_ = effects.SecondsNow();
    CommandResult main_routes =
        effects.Run({kIpCommand, "-4", "route", "show", "table", "main",
                     "default", "dev", config.ethernet_interface});
    // Defer to Android DHCP, but renew a previously managed lease after
    // restart.
    if (!sample.dhcp || main_routes.output.empty() ||
        !effects.ReadFile(kOwnedPath).empty()) {
      if (!effects.SessionsIdle()) return {};
      std::string executable = effects.HookExecutable();
      if (executable.empty()) return "DHCP hook path unavailable";
      effects.RemoveFile(kOfferPath);
      if (!effects.LaunchDhcp(config.ethernet_interface, executable)) {
        return "wired DHCP client launch failed";
      }
      return "wired DHCP requested";
    }
  }
  Lease lease;
  if (!effects.HasDhcpClient() || !lease.Read(effects.ReadFile(kOfferPath)) ||
      lease.interface != config.ethernet_interface || !effects.SessionsIdle()) {
    return {};
  }
  if (lease.cidr.empty()) {
    Clean(config, effects);
    return {};
  }
  Prefix prefix;
  if (!ParsePrefix(lease.cidr, prefix)) return "invalid DHCP offer";
  Lease old;
  old.Read(effects.ReadFile(kOwnedPath));
  if (old.interface == lease.interface &&
      ((!old.cidr.empty() && old.cidr != lease.cidr) ||
       (!old.router.empty() && old.router != lease.router))) {
    if (!Clean(config, effects)) return "DHCP change deferred";
    old = Lease{};
  }
  bool existing = HasAddress(effects, config.ethernet_interface, lease.cidr);
  if (!existing) {
    if (!effects.SessionsIdle()) return {};
    if (effects
            .Run({kIpCommand, "addr", "add", lease.cidr, "dev",
                  config.ethernet_interface})
            .code != 0) {
      return "DHCP address failed";
    }
  }
  Lease record{config.ethernet_interface,
               existing && old.cidr != lease.cidr ? "" : lease.cidr,
               old.router,
               {}};
  // Keep Android policy tables and higher-priority routes intact.
  if (!lease.router.empty() && !HasRoute(effects, lease)) {
    if (!effects.SessionsIdle()) return {};
    if (effects
            .Run({kIpCommand, "route", "add", "default", "via", lease.router,
                  "dev", config.ethernet_interface, "src",
                  lease.cidr.substr(0, lease.cidr.find('/')), "proto",
                  kRouteProtocol, "metric", kRouteMetric})
            .code != 0) {
      effects.WriteAtomically(kOwnedPath, record.Serialize());
      return "wired main route failed";
    }
    record.router = lease.router;
  }
  std::string serialized = record.Serialize();
  bool changed = effects.ReadFile(kOwnedPath) != serialized;
  if (changed && !effects.WriteAtomically(kOwnedPath, serialized)) {
    return "wired lease record write failed";
  }
  if (!effects.UpdateDns(lease.dns)) return "Ubuntu DNS update failed";
  return changed ? "wired DHCP lease applied" : "";
}
