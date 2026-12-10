#include "wireless_recovery.hpp"

#include <algorithm>
#include <cctype>
#include <sstream>
#include <string>

#include "network_utils.hpp"

namespace {
const std::string kAndroidBinaryDirectory = "/system/bin/";
const std::vector<std::string> kAdditionalHotspotNetworks{
    "192.168.87.1/24", "172.27.86.1/24", "10.253.86.1/24"};
const std::string kOwnershipPath =
    std::string(kStateDirectory) + "wireless.owned";
const std::string kBootIdPath = "/proc/sys/kernel/random/boot_id";

bool ValidRecordInterface(const std::string& interface) {
  return !interface.empty() && interface.size() <= 15 && interface != "lo" &&
         std::isalpha(static_cast<unsigned char>(interface[0])) &&
         std::all_of(interface.begin(), interface.end(),
                     [](unsigned char character) {
                       return std::isalnum(character) || character == '_' ||
                              character == '-' || character == '.';
                     });
}
}  // namespace

WirelessRecovery::WirelessRecovery(WirelessOperations& operations, Clock& clock,
                                   StateStorage& storage)
    : operations_(operations), clock_(clock), storage_(storage) {
  RestoreOwnership();
}

// 只恢复同一次启动中写下的资源归属，避免清理重启后不属于本进程的资源。
void WirelessRecovery::RestoreOwnership() {
  boot_id_ = storage_.ReadFile(kBootIdPath, 128);
  while (!boot_id_.empty() &&
         (boot_id_.back() == '\n' || boot_id_.back() == '\r')) {
    boot_id_.pop_back();
  }
  std::string serialized = storage_.ReadFile(kOwnershipPath, 4096);
  if (serialized.empty()) return;
  std::istringstream input(serialized);
  std::string version;
  std::string record_boot_id;
  std::string interface;
  std::string cidr;
  if (!std::getline(input, version) || !std::getline(input, record_boot_id) ||
      !std::getline(input, interface) || !std::getline(input, cidr) ||
      version != "1" || record_boot_id.empty() || record_boot_id != boot_id_) {
    return;
  }

  std::optional<OwnedAddress> restored_address;
  std::vector<FirewallRule> restored_rules;
  std::vector<FirewallRule> restored_pending_rules;
  bool restored_pending_address = false;
  std::string rule_line;
  while (std::getline(input, rule_line)) {
    if (rule_line == "address-cleanup") {
      restored_pending_address = true;
      continue;
    }
    std::vector<std::string> fields = SplitWords(rule_line);
    if ((fields.size() != 3 && fields.size() != 4) ||
        (fields[0] != "iptables" && fields[0] != "ip6tables") ||
        !ValidRecordInterface(fields[1]) ||
        (fields[2] != "-i" && fields[2] != "-o") ||
        (fields.size() == 4 && fields[3] != "pending" &&
         fields[3] != "required")) {
      return;
    }
    FirewallRule rule{fields[0], fields[1], fields[2]};
    restored_rules.push_back(rule);
    if (fields.size() == 4 && fields[3] == "pending") {
      restored_pending_rules.push_back(rule);
    }
  }
  if (input.bad()) return;
  if (interface.empty()) {
    if (!cidr.empty()) return;
  } else {
    if (!ValidRecordInterface(interface)) return;
    if (!cidr.empty()) {
      Prefix prefix;
      if (!ParseHostPrefix(cidr, prefix)) return;
      restored_address = OwnedAddress{interface, cidr, false};
    } else if (restored_rules.empty()) {
      return;
    }
  }
  if (restored_pending_address && !restored_address) return;
  owned_address_ = restored_address;
  owned_rules_ = restored_rules;
  pending_rules_ = restored_pending_rules;
  pending_address_cleanup_ = restored_pending_address;
}

std::string WirelessRecovery::SerializeOwnership() const {
  std::string interface;
  std::string cidr;
  if (owned_address_) {
    interface = owned_address_->interface;
    cidr = owned_address_->cidr;
  } else if (!owned_rules_.empty()) {
    interface = owned_rules_.front().interface;
  }
  std::string serialized =
      "1\n" + boot_id_ + "\n" + interface + "\n" + cidr + "\n";
  if (owned_address_ && pending_address_cleanup_) {
    serialized += "address-cleanup\n";
  }
  for (const FirewallRule& rule : owned_rules_) {
    serialized += rule.tool + " " + rule.interface + " " + rule.direction +
                  (IsPendingRule(rule) ? " pending\n" : " required\n");
  }
  return serialized;
}

bool WirelessRecovery::SaveOwnership() {
  if (!ownership_dirty_) return true;
  if (!storage_.WriteAtomically(kOwnershipPath, SerializeOwnership())) {
    return false;
  }
  ownership_dirty_ = false;
  return true;
}

bool WirelessRecovery::HasObservedAddress(const Observation& sample) {
  if (!owned_address_) return false;
  if (owned_address_->interface != sample.hotspot_interface) {
    owned_address_->observed = false;
    return false;
  }
  std::string address =
      owned_address_->cidr.substr(0, owned_address_->cidr.find('/'));
  std::vector<std::string> addresses =
      operations_.InterfaceAddresses(sample.hotspot_interface);
  if (std::find(addresses.begin(), addresses.end(), address) ==
      addresses.end()) {
    owned_address_->observed = false;
    return false;
  }
  owned_address_->observed = true;
  return true;
}

bool WirelessRecovery::DeleteOwnedAddress() {
  if (!owned_address_) {
    if (pending_address_cleanup_) {
      pending_address_cleanup_ = false;
      ownership_dirty_ = true;
    }
    return true;
  }
  std::string address =
      owned_address_->cidr.substr(0, owned_address_->cidr.find('/'));
  std::vector<std::string> addresses =
      operations_.InterfaceAddresses(owned_address_->interface);
  if (std::find(addresses.begin(), addresses.end(), address) ==
      addresses.end()) {
    owned_address_.reset();
    pending_address_cleanup_ = false;
    ownership_dirty_ = true;
    return true;
  }
  if (!operations_.SessionsIdle()) return false;
  if (!CommandSucceeded(operations_.Run({kAndroidBinaryDirectory + "ip", "addr",
                                         "del", owned_address_->cidr, "dev",
                                         owned_address_->interface}))) {
    return false;
  }
  owned_address_.reset();
  pending_address_cleanup_ = false;
  ownership_dirty_ = true;
  return true;
}

bool WirelessRecovery::SubnetUsable(const std::string& cidr,
                                    const std::string& interface) {
  Prefix prefix;
  if (!ParsePrefix(cidr, prefix)) return false;
  CommandResult routes = operations_.Run(
      {kAndroidBinaryDirectory + "ip", "-4", "route", "show", "table", "all"});
  return SubnetAvailable(prefix, routes, interface);
}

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

std::vector<std::string> WirelessRecovery::FirewallArguments(
    const FirewallRule& rule, const std::string& operation) {
  return {kAndroidBinaryDirectory + rule.tool,
          "-w",
          "1",
          operation,
          "FORWARD",
          rule.direction,
          rule.interface,
          "-m",
          "comment",
          "--comment",
          "rk3566-field-ap",
          "-j",
          "DROP"};
}

bool WirelessRecovery::IsOwnedRule(const FirewallRule& rule) const {
  return std::find_if(owned_rules_.begin(), owned_rules_.end(),
                      [&](const FirewallRule& owned) {
                        return owned.tool == rule.tool &&
                               owned.interface == rule.interface &&
                               owned.direction == rule.direction;
                      }) != owned_rules_.end();
}

bool WirelessRecovery::IsPendingRule(const FirewallRule& rule) const {
  return std::find_if(pending_rules_.begin(), pending_rules_.end(),
                      [&](const FirewallRule& pending) {
                        return pending.tool == rule.tool &&
                               pending.interface == rule.interface &&
                               pending.direction == rule.direction;
                      }) != pending_rules_.end();
}

void WirelessRecovery::MarkPendingRules(
    const std::vector<FirewallRule>& rules) {
  for (const FirewallRule& rule : rules) {
    if (IsOwnedRule(rule) && !IsPendingRule(rule)) {
      pending_rules_.push_back(rule);
      ownership_dirty_ = true;
    }
  }
}

void WirelessRecovery::ClearPendingRules(const std::string& interface) {
  size_t previous_size = pending_rules_.size();
  pending_rules_.erase(
      std::remove_if(pending_rules_.begin(), pending_rules_.end(),
                     [&](const FirewallRule& rule) {
                       return rule.interface == interface;
                     }),
      pending_rules_.end());
  if (pending_rules_.size() != previous_size) ownership_dirty_ = true;
}

void WirelessRecovery::ForgetRule(const FirewallRule& rule) {
  auto matches = [&](const FirewallRule& owned) {
    return owned.tool == rule.tool && owned.interface == rule.interface &&
           owned.direction == rule.direction;
  };
  owned_rules_.erase(
      std::remove_if(owned_rules_.begin(), owned_rules_.end(), matches),
      owned_rules_.end());
  pending_rules_.erase(
      std::remove_if(pending_rules_.begin(), pending_rules_.end(), matches),
      pending_rules_.end());
  ownership_dirty_ = true;
}

// 待清理记录保留失败或延期的操作，后续循环可以继续尝试。
bool WirelessRecovery::CleanupPendingResources() {
  std::vector<FirewallRule> pending = pending_rules_;
  bool rules_cleaned = DeleteRules(pending);
  bool address_cleaned = !pending_address_cleanup_ || DeleteOwnedAddress();
  return rules_cleaned && address_cleaned;
}

WirelessRecovery::IsolationUpdate WirelessRecovery::EnsureIsolation(
    const std::string& interface) {
  std::vector<FirewallRule> rules{{"iptables", interface, "-i"},
                                  {"iptables", interface, "-o"}};
  if (operations_.Ipv6Available()) {
    rules.push_back({"ip6tables", interface, "-i"});
    rules.push_back({"ip6tables", interface, "-o"});
  }

  IsolationUpdate update;
  for (const FirewallRule& rule : rules) {
    CommandResult check = operations_.Run(FirewallArguments(rule, "-C"));
    if (check.code == 0) continue;
    if (check.code != 1) {
      update.status = IsolationStatus::kFailed;
      return update;
    }
    if (!operations_.SessionsIdle()) {
      update.status = IsolationStatus::kDeferred;
      return update;
    }
    CommandResult inserted = operations_.Run(FirewallArguments(rule, "-I"));
    if (inserted.code != 0) {
      update.status = IsolationStatus::kFailed;
      return update;
    }
    update.inserted.push_back(rule);
    if (!IsOwnedRule(rule)) {
      owned_rules_.push_back(rule);
      ownership_dirty_ = true;
    }
  }
  return update;
}

bool WirelessRecovery::DeleteRules(const std::vector<FirewallRule>& rules) {
  bool completed = true;
  for (const FirewallRule& rule : rules) {
    if (!IsOwnedRule(rule)) continue;
    CommandResult check = operations_.Run(FirewallArguments(rule, "-C"));
    if (check.code == 1) {
      ForgetRule(rule);
      continue;
    }
    if (check.code != 0) {
      completed = false;
      continue;
    }
    if (!operations_.SessionsIdle()) return false;
    CommandResult removed = operations_.Run(FirewallArguments(rule, "-D"));
    if (removed.code != 0) {
      completed = false;
      continue;
    }
    ForgetRule(rule);
  }
  return completed;
}

std::string WirelessRecovery::StartHotspot(const Config& config) {
  std::string credential = operations_.ReadHotspotCredential();
  if (credential.empty()) return "hotspot credential unavailable";
  if (HotspotSubnet(config).empty()) return "hotspot subnet unavailable";
  if (!operations_.SessionsIdle()) return "hotspot deferred by SSH";
  IsolationUpdate isolation = EnsureIsolation(config.wifi_interface);
  if (isolation.status != IsolationStatus::kReady) {
    DeleteRules(isolation.inserted);
    MarkPendingRules(isolation.inserted);
    return "hotspot isolation deferred";
  }
  if (!operations_.SessionsIdle()) {
    DeleteRules(isolation.inserted);
    MarkPendingRules(isolation.inserted);
    return "hotspot isolation deferred";
  }
  // The credential is an argv element. Never copy command lines or output to
  // logs.
  CommandResult result = RunWifi(
      {"start-softap", config.hotspot_ssid, "wpa2", credential, "-b", "2"});
  if (!CommandSucceeded(result)) {
    DeleteRules(isolation.inserted);
    MarkPendingRules(isolation.inserted);
    return "hotspot request failed";
  }
  ClearPendingRules(config.wifi_interface);
  return "hotspot requested";
}

std::string WirelessRecovery::ServiceHotspot(const Config& config,
                                             const Observation& sample) {
  if (!sample.hotspot_active || sample.hotspot_interface.empty()) return {};
  ClearPendingRules(sample.hotspot_interface);
  IsolationUpdate isolation = EnsureIsolation(sample.hotspot_interface);
  if (isolation.status == IsolationStatus::kDeferred) {
    return "hotspot isolation deferred";
  }
  if (isolation.status != IsolationStatus::kReady) {
    return "hotspot forwarding isolation failed";
  }
  std::vector<std::string> addresses =
      operations_.InterfaceAddresses(sample.hotspot_interface);
  bool owned_observed = HasObservedAddress(sample);
  std::string owned_gateway;
  if (owned_observed) {
    owned_gateway =
        owned_address_->cidr.substr(0, owned_address_->cidr.find('/'));
  }
  bool external_address = false;
  for (const std::string& address : addresses) {
    if (!owned_observed || address != owned_gateway) external_address = true;
  }

  if (external_address) {
    if (owned_address_) {
      pending_address_cleanup_ = true;
      ownership_dirty_ = true;
    }
    if (!operations_.SessionsIdle()) {
      return "hotspot DHCP change deferred by SSH";
    }
    if (!operations_.StopHotspotDhcp()) return "hotspot DHCP stop failed";
    if (owned_address_ && !DeleteOwnedAddress()) {
      return "hotspot managed address cleanup failed";
    }
    return "hotspot has externally managed address";
  }
  if (owned_observed && pending_address_cleanup_) {
    pending_address_cleanup_ = false;
    ownership_dirty_ = true;
  }

  std::string cidr;
  if (owned_observed) {
    cidr = owned_address_->cidr;
    if (!SubnetUsable(cidr, sample.hotspot_interface)) {
      return "hotspot subnet conflict";
    }
  } else {
    cidr = HotspotSubnet(config, sample.hotspot_interface);
  }
  Prefix prefix;
  if (!ParsePrefix(cidr, prefix)) return "hotspot subnet conflict";
  std::string gateway = Ipv4String(prefix.ip);
  if (owned_observed && operations_.HotspotDhcpRunning(cidr)) return {};

  if (!operations_.SessionsIdle()) {
    return "hotspot DHCP change deferred by SSH";
  }
  if (!owned_observed && owned_address_) {
    if (!operations_.StopHotspotDhcp()) return "hotspot DHCP stop failed";
    if (!operations_.SessionsIdle()) {
      return "hotspot DHCP change deferred by SSH";
    }
    pending_address_cleanup_ = true;
    ownership_dirty_ = true;
    if (!DeleteOwnedAddress()) {
      return "hotspot managed address cleanup failed";
    }
    if (!operations_.SessionsIdle()) {
      return "hotspot DHCP change deferred by SSH";
    }
  }
  if (!owned_observed) {
    if (!CommandSucceeded(
            operations_.Run({kAndroidBinaryDirectory + "ip", "addr", "add",
                             cidr, "dev", sample.hotspot_interface}))) {
      return "hotspot address failed";
    }
    owned_address_ = OwnedAddress{sample.hotspot_interface, cidr, true};
    pending_address_cleanup_ = false;
    ownership_dirty_ = true;
  }
  if (!operations_.SessionsIdle()) {
    return "hotspot DHCP change deferred by SSH";
  }
  if (!operations_.StopHotspotDhcp()) return "hotspot DHCP stop failed";
  if (!operations_.SessionsIdle()) {
    return "hotspot DHCP change deferred by SSH";
  }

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

bool WirelessRecovery::StopHotspot(const Config& /*config*/) {
  if (!operations_.SessionsIdle()) return false;
  if (!operations_.StopHotspotDhcp()) return false;
  if (!operations_.SessionsIdle() ||
      !CommandSucceeded(RunWifi({"stop-softap"}))) {
    return false;
  }
  MarkPendingRules(owned_rules_);
  if (owned_address_) pending_address_cleanup_ = true;
  ownership_dirty_ = true;
  std::vector<FirewallRule> owned_rules = owned_rules_;
  bool rules_cleaned = DeleteRules(owned_rules);
  bool address_cleaned = DeleteOwnedAddress();
  if (!SaveOwnership()) return false;
  return rules_cleaned && address_cleaned;
}

WirelessRecovery::StationOutcome WirelessRecovery::StartStation(
    const Config& config) {
  if (!operations_.SessionsIdle()) {
    return {StationState::kDeferred, "station deferred by SSH"};
  }
  if (!CommandSucceeded(RunWifi({"set-wifi-enabled", "enabled"}))) {
    return {StationState::kFailed, "station enable failed"};
  }
  if (!operations_.SessionsIdle()) {
    return {StationState::kDeferred, "station deferred by SSH"};
  }
  CommandResult result = operations_.Run(
      {"/vendor/bin/wpa_cli", "-i", config.wifi_interface, "set", "freq_list",
       "2412 2417 2422 2427 2432 2437 2442 2447 2452 2457 2462 2467 2472 "
       "2484"});
  if (CommandSucceeded(result) &&
      result.output.find("OK") != std::string::npos) {
    return {StationState::kConfirmed, "2.4 GHz station requested"};
  }
  return {StationState::kUnconfirmed,
          "station requested; band restriction unconfirmed"};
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
        StationOutcome outcome = StartStation(config);
        reason = outcome.diagnostic;
        wifi_initialized_ = outcome.state == StationState::kConfirmed;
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
      StationOutcome outcome = StartStation(config);
      reason = outcome.diagnostic;
    } else {
      reason = "hotspot stop deferred or failed";
    }
  } else if (sample.hotspot_active && now - last_service_seconds_ >= 10) {
    last_service_seconds_ = now;
    std::string note = ServiceHotspot(config, sample);
    if (!note.empty()) reason = note;
  } else if (!sample.hotspot_active) {
    if (!operations_.SessionsIdle()) {
      reason = "hotspot DHCP change deferred by SSH";
    } else if (!operations_.StopHotspotDhcp()) {
      reason = "hotspot DHCP stop failed";
    } else if (!CleanupPendingResources()) {
      reason = "hotspot cleanup incomplete";
    }
  }
  if (!SaveOwnership()) return "hotspot ownership record write failed";
  return reason;
}

void WirelessRecovery::ResetForConfiguration() {
  policy_ = Policy{};
  wifi_initialized_ = false;
}
