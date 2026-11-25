#include "wireless_recovery.hpp"

#include <algorithm>
#include <string>

#include "network_utils.hpp"

namespace {
const std::string kAndroidBinaryDirectory = "/system/bin/";
const std::vector<std::string> kAdditionalHotspotNetworks{
    "192.168.87.1/24", "172.27.86.1/24", "10.253.86.1/24"};
}  // namespace

CommandResult WirelessRecovery::RunWifi(std::vector<std::string> arguments) {
  arguments.insert(arguments.begin(),
                   {kAndroidBinaryDirectory + "cmd", "wifi"});
  return operations_.Run(arguments, 5000);
}

std::string WirelessRecovery::HotspotSubnet(const Config& config,
                                            const std::string& interface) {
  CommandResult routes = operations_.Run(
      {kAndroidBinaryDirectory + "ip", "-4", "route", "show", "table", "all"});
  Prefix fallback;
  ParsePrefix(config.fallback_cidr, fallback);
  std::vector<std::string> candidates{config.hotspot_cidr};
  candidates.insert(candidates.end(), kAdditionalHotspotNetworks.begin(),
                    kAdditionalHotspotNetworks.end());
  for (const std::string& cidr : candidates) {
    Prefix prefix;
    if (ParsePrefix(cidr, prefix) && !prefix.Overlaps(fallback) &&
        SubnetAvailable(prefix, routes, interface)) {
      return cidr;
    }
  }
  return {};
}

bool WirelessRecovery::ForwardGuard(const std::string& interface, bool enable) {
  for (const std::string& tool :
       {std::string("iptables"), std::string("ip6tables")}) {
    if (tool == "ip6tables" && !operations_.Ipv6Available()) continue;
    for (const std::string& direction :
         {std::string("-i"), std::string("-o")}) {
      std::vector<std::string> rule{kAndroidBinaryDirectory + tool,
                                    "-w",
                                    "1",
                                    "-C",
                                    "FORWARD",
                                    direction,
                                    interface,
                                    "-m",
                                    "comment",
                                    "--comment",
                                    "rk3566-field-ap",
                                    "-j",
                                    "DROP"};
      CommandResult check = operations_.Run(rule);
      if (check.code == 0 && enable) continue;
      if (check.code != 0 && !enable) continue;
      rule[3] = enable ? "-I" : "-D";
      if (operations_.Run(rule).code != 0) return false;
    }
  }
  return true;
}

std::string WirelessRecovery::StartHotspot(const Config& config) {
  std::string credential = operations_.ReadHotspotCredential();
  if (credential.empty()) return "hotspot credential unavailable";
  if (HotspotSubnet(config).empty()) return "hotspot subnet unavailable";
  if (!operations_.SessionsIdle()) return "hotspot deferred by SSH";
  if (!ForwardGuard(config.wifi_interface, true) ||
      !operations_.SessionsIdle()) {
    ForwardGuard(config.wifi_interface, false);
    return "hotspot isolation deferred";
  }
  // The credential is an argv element. Never copy command lines or output to
  // logs.
  CommandResult result = RunWifi(
      {"start-softap", config.hotspot_ssid, "wpa2", credential, "-b", "2"});
  if (!CommandSucceeded(result)) ForwardGuard(config.wifi_interface, false);
  return CommandSucceeded(result) ? "hotspot requested"
                                  : "hotspot request failed";
}

std::string WirelessRecovery::ServiceHotspot(const Config& config,
                                             const Observation& sample) {
  if (!sample.hotspot_active || sample.hotspot_interface.empty()) return {};
  std::string cidr = HotspotSubnet(config, sample.hotspot_interface);
  Prefix prefix;
  if (!ParsePrefix(cidr, prefix)) return "hotspot subnet conflict";
  std::string gateway = Ipv4String(prefix.ip);
  bool owned_address = false;
  bool external_address = false;
  for (const std::string& address :
       operations_.InterfaceAddresses(sample.hotspot_interface)) {
    if (address == gateway) {
      owned_address = true;
    } else {
      external_address = true;
    }
  }
  if (external_address) {
    if (!operations_.SessionsIdle())
      return "hotspot DHCP change deferred by SSH";
    if (!operations_.StopHotspotDhcp()) return "hotspot DHCP stop failed";
    if (owned_address && !CommandSucceeded(operations_.Run(
                             {kAndroidBinaryDirectory + "ip", "addr", "del",
                              cidr, "dev", sample.hotspot_interface}))) {
      return "hotspot managed address cleanup failed";
    }
    return "hotspot has externally managed address";
  }
  if (operations_.HotspotDhcpRunning(cidr) &&
      sample.hotspot_address == gateway) {
    return {};
  }
  if (!operations_.SessionsIdle()) return "hotspot DHCP change deferred by SSH";
  if (!ForwardGuard(sample.hotspot_interface, true)) {
    return "hotspot forwarding isolation failed";
  }
  if (sample.hotspot_address.empty() &&
      !CommandSucceeded(
          operations_.Run({kAndroidBinaryDirectory + "ip", "addr", "add", cidr,
                           "dev", sample.hotspot_interface}))) {
    return "hotspot address failed";
  }
  if (!operations_.StopHotspotDhcp()) return "hotspot DHCP stop failed";
  uint32_t low = (prefix.ip & prefix.mask) + 1;
  uint32_t high = (prefix.ip | ~prefix.mask) - 1;
  if (prefix.ip - low > high - prefix.ip) {
    high = prefix.ip - 1;
  } else {
    low = prefix.ip + 1;
  }
  std::vector<std::string> arguments{
      kAndroidBinaryDirectory + "dnsmasq",
      "--keep-in-foreground",
      "--conf-file=/dev/null",
      "--port=0",
      "--bind-interfaces",
      "--interface=" + sample.hotspot_interface,
      "--except-interface=lo",
      "--dhcp-authoritative",
      "--pid-file=",
      "--dhcp-leasefile=" + std::string(kStateDirectory) + "dhcp.leases",
      "--dhcp-option=3," + gateway,
      "--dhcp-option=6",
      "--dhcp-range=" + Ipv4String(low) + "," + Ipv4String(high) + "," +
          Ipv4String(prefix.mask) + ",1h"};
  if (!operations_.StartHotspotDhcp(arguments, cidr)) {
    return "hotspot DHCP launch failed";
  }
  return "hotspot DHCP requested";
}

bool WirelessRecovery::StopHotspot(const Config& config) {
  if (!operations_.SessionsIdle()) return false;
  if (!operations_.StopHotspotDhcp()) return false;
  if (!operations_.SessionsIdle() ||
      !CommandSucceeded(RunWifi({"stop-softap"}))) {
    return false;
  }
  ForwardGuard(config.wifi_interface, false);
  // The radio may retain its AP address across mode changes.
  std::vector<std::string> candidates{config.hotspot_cidr};
  candidates.insert(candidates.end(), kAdditionalHotspotNetworks.begin(),
                    kAdditionalHotspotNetworks.end());
  for (const std::string& cidr : candidates) {
    std::vector<std::string> addresses =
        operations_.InterfaceAddresses(config.wifi_interface);
    if (!addresses.empty() &&
        addresses.front() == cidr.substr(0, cidr.find('/')) &&
        operations_.SessionsIdle()) {
      operations_.Run({kAndroidBinaryDirectory + "ip", "addr", "del", cidr,
                       "dev", config.wifi_interface});
    }
  }
  return true;
}

std::string WirelessRecovery::StartStation(const Config& config) {
  if (!operations_.SessionsIdle()) return "station deferred by SSH";
  if (!CommandSucceeded(RunWifi({"set-wifi-enabled", "enabled"}))) {
    return "station enable failed";
  }
  CommandResult result = operations_.Run(
      {"/vendor/bin/wpa_cli", "-i", config.wifi_interface, "set", "freq_list",
       "2412 2417 2422 2427 2432 2437 2442 2447 2452 2457 2462 2467 2472 "
       "2484"});
  return CommandSucceeded(result) &&
                 result.output.find("OK") != std::string::npos
             ? "2.4 GHz station requested"
             : "station requested; band restriction unconfirmed";
}

std::string WirelessRecovery::Recover(const Config& config,
                                      const Observation& sample, int64_t now) {
  std::string reason;
  if (sample.sessions == Sessions::kIdle &&
      now - last_initialization_seconds_ >= 10) {
    last_initialization_seconds_ = now;
    if (!wifi_initialized_ && sample.ready) {
      if (sample.hotspot_active || sample.wifi_healthy) {
        wifi_initialized_ = true;
      } else {
        reason = StartStation(config);
        wifi_initialized_ = reason == "2.4 GHz station requested";
      }
    }
  }
  Decision decision = policy_.Step(now, config, sample);
  if (decision.wireless != Action::kNone && now - last_hotspot_seconds_ >= 15) {
    last_hotspot_seconds_ = now;
    if (decision.wireless == Action::kStartHotspot) {
      reason = StartHotspot(config);
    } else if (StopHotspot(config)) {
      policy_.RetryStarted(clock_.SecondsNow());
      reason = StartStation(config);
    } else {
      reason = "hotspot stop deferred or failed";
    }
  } else if (sample.hotspot_active && now - last_service_seconds_ >= 10) {
    last_service_seconds_ = now;
    std::string note = ServiceHotspot(config, sample);
    if (!note.empty()) reason = note;
  } else if (!sample.hotspot_active && !operations_.StopHotspotDhcp()) {
    reason = "hotspot DHCP stop failed";
  }
  return reason;
}

void WirelessRecovery::ResetForConfiguration() {
  policy_ = Policy{};
  wifi_initialized_ = false;
}
