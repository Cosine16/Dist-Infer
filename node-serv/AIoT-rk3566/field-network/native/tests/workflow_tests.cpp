#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <functional>
#include <map>
#include <string>
#include <vector>

#include "configuration_coordinator.hpp"
#include "ssh_supervisor.hpp"
#include "status_reporting.hpp"
#include "wireless_recovery.hpp"

#define CHECK(expression)                                           \
  do {                                                              \
    if (!(expression)) {                                            \
      std::fprintf(stderr, "line %d: %s\n", __LINE__, #expression); \
      std::exit(1);                                                 \
    }                                                               \
  } while (false)

namespace {
std::string Joined(const std::vector<std::string>& arguments) {
  std::string result;
  for (const std::string& argument : arguments) {
    if (!result.empty()) result += " ";
    result += argument;
  }
  return result;
}

std::string ConfigJson(int revision, const std::string& ssid = "RK3566-Field") {
  return std::string("{\"version\":1,\"revision\":") +
         std::to_string(revision) +
         ",\"ethernetInterface\":\"eth0\",\"wifiInterface\":\"wlan0\","
         "\"fallbackCidr\":\"192.168.137.203/24\","
         "\"hotspotCidr\":\"192.168.86.1/24\",\"hotspotSsid\":\"" +
         ssid +
         "\",\"dhcpWaitSeconds\":45,\"hotspotIdleSeconds\":300,"
         "\"staRetrySeconds\":30,\"linkFailureSeconds\":30}";
}

const std::string kOwnershipPath =
    std::string(kStateDirectory) + "wireless.owned";
const std::string kBootIdPath = "/proc/sys/kernel/random/boot_id";

std::string OwnershipRecord(const std::string& boot_id,
                            const std::string& interface,
                            const std::string& cidr,
                            const std::string& rules = "") {
  return "1\n" + boot_id + "\n" + interface + "\n" + cidr + "\n" + rules;
}

class FakeClock final : public Clock {
 public:
  int64_t SecondsNow() override { return now_; }
  int64_t now_ = 100;
};

class FakeStorage final : public StateStorage {
 public:
  std::string ReadFile(const std::string& path,
                       size_t /*limit*/ = 8192) override {
    auto found = files_.find(path);
    return found == files_.end() ? "" : found->second;
  }
  bool WriteAtomically(const std::string& path,
                       const std::string& contents) override {
    ++write_attempts_;
    if (!write_result_) return false;
    files_[path] = contents;
    return true;
  }
  void RemoveFile(const std::string& path) override { files_.erase(path); }

  std::map<std::string, std::string> files_;
  int write_attempts_ = 0;
  bool write_result_ = true;
};

class FakeSsh final : public SshOperations {
 public:
  SshObservation Observe() override { return observation_; }
  bool SessionsIdle() override {
    ++safe_calls_;
    if (safe_calls_ > safety_.size()) return safety_.back();
    return safety_[safe_calls_ - 1];
  }
  CommandResult ReadInitServiceState() override {
    ++state_calls_;
    return init_state_;
  }
  CommandResult RequestInitServiceStart() override {
    ++start_calls_;
    return start_result_;
  }

  SshObservation observation_;
  std::vector<bool> safety_{true};
  size_t safe_calls_ = 0;
  CommandResult init_state_{0, "stopped"};
  CommandResult start_result_{0, {}};
  int state_calls_ = 0;
  int start_calls_ = 0;
};

class FakeWired final : public WiredLeaseEffects {
 public:
  CommandResult Run(const std::vector<std::string>&,
                    unsigned /*timeout_ms*/ = 3000) override {
    return {0, {}};
  }
  std::string ReadFile(const std::string&) override { return {}; }
  bool WriteAtomically(const std::string&, const std::string&) override {
    return true;
  }
  void RemoveFile(const std::string&) override {}
  int64_t SecondsNow() override { return 100; }
  bool SessionsIdle() override { return true; }
  std::string HookExecutable() override { return "/hook"; }
  bool HasDhcpClient() override { return false; }
  bool LaunchDhcp(const std::string&, const std::string&) override {
    return true;
  }
  bool DhcpClientExited() override { return false; }
  bool StopDhcpClient() override { return true; }
  bool UpdateDns(const std::string&) override { return true; }
  bool EthernetInterfaceExists(const std::string&) override { return true; }
  std::vector<std::string> InterfaceAddresses(const std::string&) override {
    return {};
  }
};

std::string FirewallCommand(const std::string& tool,
                            const std::string& direction,
                            const std::string& operation,
                            const std::string& interface = "wlan0") {
  return "/system/bin/" + tool + " -w 1 " + operation + " FORWARD " +
         direction + " " + interface +
         " -m comment --comment rk3566-field-ap -j DROP";
}

class FakeWireless final : public WirelessOperations {
 public:
  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned /*timeout_ms*/ = 3000) override {
    std::string command = Joined(arguments);
    commands_.push_back(command);
    if (command.find(" route show ") != std::string::npos) {
      AfterCommand(command);
      return routes_;
    }
    auto override_result = command_results_.find(command);
    if (override_result != command_results_.end()) {
      AfterCommand(command);
      return override_result->second;
    }
    if (IsFirewallCommand(arguments)) {
      CommandResult result = ApplyFirewallCommand(arguments);
      AfterCommand(command);
      return result;
    }
    if (IsAddressCommand(arguments) && command_result_.code == 0) {
      ApplyAddressCommand(arguments);
    }
    AfterCommand(command);
    return command_result_;
  }
  std::string ReadFile(const std::string& path,
                       size_t /*limit*/ = 8192) override {
    auto found = files_.find(path);
    return found == files_.end() ? "" : found->second;
  }
  std::vector<std::string> InterfaceAddresses(
      const std::string& interface) override {
    if (!interface_addresses_.empty()) return interface_addresses_[interface];
    return addresses_;
  }
  std::string ReadHotspotCredential() override { return credential_; }
  bool SessionsIdle() override {
    if (operation_driven_sessions_) return sessions_idle_;
    ++safe_calls_;
    if (safe_calls_ > safety_.size()) return safety_.back();
    return safety_[safe_calls_ - 1];
  }
  bool Ipv6Available() override { return ipv6_available_; }
  bool HotspotDhcpRunning(const std::string& network) override {
    return dhcp_running_ && dhcp_network_ == network;
  }
  bool StartHotspotDhcp(const std::vector<std::string>& arguments,
                        const std::string& network) override {
    ++start_calls_;
    if (!launch_result_) return false;
    dhcp_running_ = true;
    dhcp_network_ = network;
    dhcp_arguments_ = Joined(arguments);
    return true;
  }
  bool StopHotspotDhcp() override {
    if (dhcp_running_) ++stop_calls_;
    if (!stop_result_) return false;
    dhcp_running_ = false;
    dhcp_network_.clear();
    if (after_dhcp_stop_) after_dhcp_stop_();
    return true;
  }

  bool Ran(const std::string& command) const {
    return std::find(commands_.begin(), commands_.end(), command) !=
           commands_.end();
  }
  bool FirewallRulePresent(const std::string& tool,
                           const std::string& direction,
                           const std::string& interface = "wlan0") const {
    return HasFirewallRule(FirewallCommand(tool, direction, "-C", interface));
  }

  bool stop_result_ = true;
  std::vector<std::string> commands_;
  std::map<std::string, std::string> files_;
  std::map<std::string, CommandResult> command_results_;
  std::vector<std::string> addresses_;
  std::map<std::string, std::vector<std::string>> interface_addresses_;
  std::vector<std::string> firewall_rules_;
  std::string credential_ = "field-test-password";
  std::vector<bool> safety_{true};
  size_t safe_calls_ = 0;
  bool operation_driven_sessions_ = false;
  bool sessions_idle_ = true;
  std::function<void(const std::string&)> after_command_;
  std::function<void()> after_dhcp_stop_;
  bool ipv6_available_ = false;
  CommandResult routes_{0, {}};
  CommandResult command_result_{0, {}};
  bool dhcp_running_ = false;
  std::string dhcp_network_;
  std::string dhcp_arguments_;
  bool launch_result_ = true;
  int start_calls_ = 0;
  int stop_calls_ = 0;

 private:
  bool IsFirewallCommand(const std::vector<std::string>& arguments) const {
    if (arguments.size() != 13 || arguments[4] != "FORWARD") return false;
    return arguments[0] == "/system/bin/iptables" ||
           arguments[0] == "/system/bin/ip6tables";
  }

  bool IsAddressCommand(const std::vector<std::string>& arguments) const {
    return arguments.size() >= 4 && arguments[0] == "/system/bin/ip" &&
           arguments[1] == "addr" &&
           (arguments[2] == "add" || arguments[2] == "del");
  }

  bool HasFirewallRule(const std::string& check_command) const {
    return std::find(firewall_rules_.begin(), firewall_rules_.end(),
                     check_command) != firewall_rules_.end();
  }

  CommandResult ApplyFirewallCommand(
      const std::vector<std::string>& arguments) {
    std::string tool = arguments[0].find("ip6tables") != std::string::npos
                           ? "ip6tables"
                           : "iptables";
    std::string check_command =
        FirewallCommand(tool, arguments[5], "-C", arguments[6]);
    bool present = HasFirewallRule(check_command);
    if (arguments[3] == "-C") return {present ? 0 : 1, {}};
    if (arguments[3] == "-I") {
      if (!present) firewall_rules_.push_back(check_command);
      return {0, {}};
    }
    if (arguments[3] == "-D") {
      if (!present) return {1, {}};
      firewall_rules_.erase(std::find(firewall_rules_.begin(),
                                      firewall_rules_.end(), check_command));
      return {0, {}};
    }
    return {1, {}};
  }

  void ApplyAddressCommand(const std::vector<std::string>& arguments) {
    std::string address = arguments[3].substr(0, arguments[3].find('/'));
    std::vector<std::string>* addresses = &addresses_;
    if (!interface_addresses_.empty()) {
      addresses = &interface_addresses_[arguments[5]];
    }
    if (arguments[2] == "add") {
      if (std::find(addresses->begin(), addresses->end(), address) ==
          addresses->end()) {
        addresses->push_back(address);
      }
      return;
    }
    addresses->erase(std::remove(addresses->begin(), addresses->end(), address),
                     addresses->end());
  }

  void AfterCommand(const std::string& command) {
    if (after_command_) after_command_(command);
  }
};

Observation HotspotSample() {
  Observation sample;
  sample.ready = true;
  sample.hotspot_active = true;
  sample.hotspot_interface = "wlan0";
  sample.sessions = Sessions::kIdle;
  return sample;
}

void TestWirelessExternalAddressPrecedence() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  // Establish ownership through an actual addition, not address equality.
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  operations.addresses_.push_back("192.168.86.20");
  sample.hotspot_address = "192.168.86.20";
  operations.safety_ = {false};
  operations.safe_calls_ = 0;

  CHECK(recovery.Recover(Config{}, sample, 10) ==
        "hotspot DHCP change deferred by SSH");
  CHECK(operations.stop_calls_ == 0);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));

  operations.safety_ = {true};
  operations.safe_calls_ = 0;
  operations.stop_result_ = false;
  CHECK(recovery.Recover(Config{}, sample, 20) == "hotspot DHCP stop failed");
  CHECK(operations.stop_calls_ == 1);
  CHECK(operations.dhcp_running_);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));

  operations.stop_result_ = true;
  CHECK(recovery.Recover(Config{}, sample, 30) ==
        "hotspot has externally managed address");
  CHECK(operations.stop_calls_ == 2);
  CHECK(operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
  CHECK(operations.start_calls_ == 1);
}

void TestWirelessFreshSessionCheck() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample;
  sample.ready = true;
  sample.wifi_healthy = true;
  sample.sessions = Sessions::kIdle;
  CHECK(recovery.Recover(Config{}, sample, 0).empty());

  sample.wifi_healthy = false;
  operations.safety_ = {false};
  CHECK(recovery.Recover(Config{}, sample, 45) == "hotspot deferred by SSH");
  CHECK(
      !operations.Ran("/system/bin/cmd wifi start-softap RK3566-Field wpa2 "
                      "field-test-password -b 2"));
}

void TestWirelessStopFailure() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  operations.dhcp_network_ = "192.168.87.1/24";
  operations.stop_result_ = false;
  sample.hotspot_address = "192.168.86.1";

  CHECK(recovery.Recover(Config{}, sample, 10) == "hotspot DHCP stop failed");
  CHECK(operations.dhcp_running_);
  CHECK(operations.dhcp_network_ == "192.168.87.1/24");
  CHECK(operations.start_calls_ == 1);

  operations.stop_result_ = true;
  CHECK(recovery.Recover(Config{}, sample, 20) == "hotspot DHCP requested");
  CHECK(operations.start_calls_ == 2);
  CHECK(operations.dhcp_network_ == "192.168.86.1/24");
}

void TestWirelessDhcpWorkflow() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  CHECK(operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan0"));
  CHECK(operations.start_calls_ == 1);
  CHECK(operations.dhcp_arguments_.find("--interface=wlan0") !=
        std::string::npos);
  CHECK(operations.dhcp_arguments_.find(
            "--dhcp-range=192.168.86.2,192.168.86.254,255.255.255.0,1h") !=
        std::string::npos);
}

void TestStopHotspotOrdering() {
  FakeClock clock;
  FakeWireless operations;
  operations.addresses_ = {"192.168.86.20"};
  operations.dhcp_running_ = true;
  operations.dhcp_network_ = "192.168.86.1/24";
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_address = "192.168.86.20";
  sample.saved_wifi_candidate = true;
  CHECK(recovery.Recover(Config{}, sample, 0) ==
        "hotspot has externally managed address");

  operations.commands_.clear();
  operations.dhcp_running_ = true;
  operations.dhcp_network_ = "192.168.86.1/24";
  operations.stop_result_ = false;
  operations.safety_ = {true};
  operations.safe_calls_ = 0;
  CHECK(recovery.Recover(Config{}, sample, 300) ==
        "hotspot stop deferred or failed");
  CHECK(operations.safe_calls_ == 1);
  CHECK(operations.dhcp_running_);
  // No softap teardown, station replacement, forwarding, or address command
  // runs.
  CHECK(operations.commands_.empty());

  operations.stop_result_ = true;
  operations.dhcp_running_ = true;
  operations.dhcp_network_ = "192.168.86.1/24";
  operations.safety_ = {true, false};
  operations.safe_calls_ = 0;
  CHECK(recovery.Recover(Config{}, sample, 315) ==
        "hotspot stop deferred or failed");
  // A fresh active/unknown observation after the DHCP stop blocks the AP
  // switch.
  CHECK(operations.safe_calls_ == 2);
  CHECK(!operations.dhcp_running_);
  CHECK(operations.commands_.empty());
}

void TestSshSupervision() {
  FakeSsh operations;
  SshSupervisor supervisor(operations);
  SshObservation observation;
  observation.listener = true;
  CHECK(supervisor.Recover(true, 0, observation).empty());
  CHECK(operations.state_calls_ == 0);

  observation.listener = false;
  operations.safety_ = {false};
  CHECK(supervisor.Recover(true, 0, observation) ==
        "sshd listener missing; awaiting init");
  CHECK(operations.start_calls_ == 0);

  FakeSsh recovering_operations;
  SshSupervisor recovering(recovering_operations);
  CHECK(recovering.Recover(true, 0, observation) ==
        "sshd init start requested");
  CHECK(recovering_operations.start_calls_ == 1);
  CHECK(recovering.Recover(true, 30, observation).empty());
  CHECK(recovering_operations.state_calls_ == 1);
  CHECK(recovering.Recover(true, 60, observation) ==
        "sshd init start requested");
  CHECK(recovering_operations.start_calls_ == 2);
}

void TestConfigurationCoordination() {
  FakeStorage storage;
  FakeSsh ssh;
  FakeWired wired_effects;
  WiredRecovery wired(wired_effects);
  FakeClock clock;
  FakeWireless wireless_operations;
  WirelessRecovery wireless(wireless_operations, clock, storage);
  ConfigurationCoordinator coordinator(storage, ssh, wired, wireless);
  coordinator.Restore(ConfigJson(1));
  CHECK(coordinator.IsConfigured());
  CHECK(coordinator.GetConfig().revision == 1);

  Observation observation;
  observation.sessions = Sessions::kActive;
  ConfigurationUpdate update =
      coordinator.ApplyDesired(ConfigJson(2, "RK3566-New"), observation);
  CHECK(!update.applied);
  CHECK(update.reason == "configuration pending session exit");
  CHECK(storage.write_attempts_ == 0);

  observation.sessions = Sessions::kIdle;
  ssh.safety_ = {false};
  ssh.safe_calls_ = 0;
  update = coordinator.ApplyDesired(ConfigJson(2, "RK3566-New"), observation);
  CHECK(update.reason == "configuration pending session exit");
  CHECK(storage.write_attempts_ == 0);

  ssh.safety_ = {true};
  ssh.safe_calls_ = 0;
  observation.hotspot_active = true;
  observation.hotspot_interface = "wlan0";
  wireless_operations.safety_ = {false};
  wireless_operations.safe_calls_ = 0;
  update = coordinator.ApplyDesired(ConfigJson(2, "RK3566-New"), observation);
  CHECK(!update.applied);
  CHECK(update.reason == "configuration application incomplete");
  CHECK(storage.write_attempts_ == 0);

  wireless_operations.safety_ = {true};
  wireless_operations.safe_calls_ = 0;
  update = coordinator.ApplyDesired(ConfigJson(2, "RK3566-New"), observation);
  CHECK(update.applied);
  CHECK(update.reason == "configuration applied");
  CHECK(coordinator.GetConfig().revision == 2);
  CHECK(coordinator.GetConfig().hotspot_ssid == "RK3566-New");
  CHECK(storage.files_[std::string(kStateDirectory) + "applied.json"] ==
        ConfigJson(2, "RK3566-New"));
  CHECK(wireless_operations.Ran("/system/bin/cmd wifi stop-softap"));

  int writes = storage.write_attempts_;
  update = coordinator.ApplyDesired(ConfigJson(2, "RK3566-New"), observation);
  CHECK(update.reason.empty());
  CHECK(storage.write_attempts_ == writes);
  update = coordinator.ApplyDesired("not json", observation);
  CHECK(update.reason == "invalid or missing desired config");
}

void TestInitialConfiguration() {
  FakeStorage storage;
  FakeSsh ssh;
  FakeWired wired_effects;
  WiredRecovery wired(wired_effects);
  FakeClock clock;
  FakeWireless wireless_operations;
  WirelessRecovery wireless(wireless_operations, clock, storage);
  ConfigurationCoordinator coordinator(storage, ssh, wired, wireless);
  Observation observation;
  observation.sessions = Sessions::kIdle;
  ConfigurationUpdate update =
      coordinator.ApplyDesired(ConfigJson(7), observation);
  CHECK(update.applied);
  CHECK(coordinator.IsConfigured());
  CHECK(coordinator.GetConfig().revision == 7);
  CHECK(wireless_operations.commands_.empty());
}

void TestStatusCompatibility() {
  Observation observation;
  CHECK(
      FormatStatus(observation, Mode::kWaiting, 0, "started") ==
      "{\"ethernetCarrier\":false,\"ethernetAddress\":\"\",\"wifiAddress\":"
      "\"\","
      "\"wifiFrequencyMHz\":0,\"hotspotActive\":false,\"hotspotAddress\":\"\","
      "\"sshListening\":false,\"sessionState\":\"unknown\","
      "\"sessionLocalAddresses\":\"\",\"tailnetState\":\"\","
      "\"androidInternetValidation\":\"\",\"mode\":\"waiting\",\"ready\":false,"
      "\"appliedRevision\":0,\"reason\":\"started\"}\n");

  observation.carrier = true;
  observation.ethernet_address = "192.168.137.10";
  observation.sessions = Sessions::kActive;
  observation.ready = true;
  CHECK(
      FormatStatus(observation, Mode::kHealthy, 12, "quote\"\\\n") ==
      "{\"ethernetCarrier\":true,\"ethernetAddress\":\"192.168.137.10\","
      "\"wifiAddress\":\"\",\"wifiFrequencyMHz\":0,\"hotspotActive\":false,"
      "\"hotspotAddress\":\"\",\"sshListening\":false,\"sessionState\":"
      "\"active\","
      "\"sessionLocalAddresses\":\"\",\"tailnetState\":\"\","
      "\"androidInternetValidation\":\"\",\"mode\":\"healthy\",\"ready\":true,"
      "\"appliedRevision\":12,\"reason\":\"quote\\\"\\\\\"}\n");
}
std::string RequestHotspot(WirelessRecovery& recovery) {
  Observation sample;
  sample.ready = true;
  sample.wifi_healthy = true;
  sample.sessions = Sessions::kIdle;
  CHECK(recovery.Recover(Config{}, sample, 0).empty());
  sample.wifi_healthy = false;
  return recovery.Recover(Config{}, sample, 45);
}

void TestAlternateSubnetRemainsStable() {
  FakeClock clock;
  FakeWireless operations;
  operations.routes_ = {0, "192.168.86.0/24 dev eth1"};
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  CHECK(operations.addresses_ == std::vector<std::string>{"192.168.87.1"});
  CHECK(operations.dhcp_running_);
  CHECK(operations.dhcp_network_ == "192.168.87.1/24");

  operations.routes_ = {0, {}};
  sample.hotspot_address = "192.168.87.1";
  CHECK(recovery.Recover(Config{}, sample, 10).empty());
  CHECK(operations.dhcp_running_);
  CHECK(operations.dhcp_network_ == "192.168.87.1/24");
  CHECK(operations.start_calls_ == 1);
  CHECK(operations.stop_calls_ == 0);

  operations.dhcp_running_ = false;
  operations.dhcp_network_.clear();
  CHECK(recovery.Recover(Config{}, sample, 20) == "hotspot DHCP requested");
  CHECK(operations.dhcp_network_ == "192.168.87.1/24");
  CHECK(operations.start_calls_ == 2);
}

void TestFirewallInsertFailurePreservesPreexistingRules() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  operations.firewall_rules_ = {FirewallCommand("iptables", "-i", "-C")};
  operations.command_results_[FirewallCommand("ip6tables", "-i", "-I")] = {
      1, "failed"};
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot isolation deferred");
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(!operations.FirewallRulePresent("iptables", "-o"));
  CHECK(!operations.FirewallRulePresent("ip6tables", "-i"));
}

void TestFirewallApFailurePreservesPreexistingRules() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  for (const std::string& tool :
       {std::string("iptables"), std::string("ip6tables")}) {
    for (const std::string& direction :
         {std::string("-i"), std::string("-o")}) {
      operations.firewall_rules_.push_back(
          FirewallCommand(tool, direction, "-C"));
    }
  }
  operations.command_results_
      ["/system/bin/cmd wifi start-softap RK3566-Field wpa2 "
       "field-test-password -b 2"] = {1, "failed"};
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot request failed");
  for (const std::string& tool :
       {std::string("iptables"), std::string("ip6tables")}) {
    for (const std::string& direction :
         {std::string("-i"), std::string("-o")}) {
      CHECK(operations.FirewallRulePresent(tool, direction));
    }
  }
}

void TestFirewallRollbackDefersAfterIsolationSessionChange() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  std::string final_insert = FirewallCommand("ip6tables", "-o", "-I");
  operations.after_command_ = [&](const std::string& command) {
    if (command == final_insert) operations.sessions_idle_ = false;
  };
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot isolation deferred");
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-D")));
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
}

void TestFirewallRollbackDefersAfterApCommandSessionChange() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  std::string start_ap =
      "/system/bin/cmd wifi start-softap RK3566-Field wpa2 "
      "field-test-password -b 2";
  operations.command_results_[start_ap] = {1, "failed"};
  operations.after_command_ = [&](const std::string& command) {
    if (command == start_ap) operations.sessions_idle_ = false;
  };
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot request failed");
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-D")));
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
  operations.after_command_ = nullptr;
  operations.sessions_idle_ = true;
  CHECK(recovery.StopHotspot(Config{}));
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
  CHECK(!operations.FirewallRulePresent("ip6tables", "-o"));
}

void TestSessionChangeDuringDhcpStopPreventsAddressDelete() {
  FakeClock clock;
  FakeWireless operations;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  CHECK(operations.FirewallRulePresent("iptables", "-i"));

  operations.addresses_.push_back("192.168.86.20");
  sample.hotspot_address = "192.168.86.20";
  operations.after_dhcp_stop_ = [&]() { operations.sessions_idle_ = false; };
  recovery.Recover(Config{}, sample, 10);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
  CHECK(std::find(operations.addresses_.begin(), operations.addresses_.end(),
                  "192.168.86.1") != operations.addresses_.end());
}

void TestSessionChangeDuringFirewallPreventsAddressAdd() {
  FakeClock clock;
  FakeWireless operations;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  std::string final_insert = FirewallCommand("iptables", "-o", "-I");
  operations.after_command_ = [&](const std::string& command) {
    if (command == final_insert) operations.sessions_idle_ = false;
  };
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  recovery.Recover(Config{}, sample, 0);
  CHECK(!operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan0"));
  CHECK(operations.addresses_.empty());
  CHECK(operations.start_calls_ == 0);
}

void TestExternalAddressReceivesForwardingIsolation() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  operations.routes_ = {2, "route inventory unavailable"};
  operations.addresses_ = {"192.168.86.20"};
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = false;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_address = "192.168.86.20";

  CHECK(!recovery.Recover(Config{}, sample, 0).empty());
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-I")));
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.20/24 dev wlan0"));
  CHECK(operations.start_calls_ == 0);

  operations.sessions_idle_ = true;
  recovery.Recover(Config{}, sample, 10);
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("iptables", "-o"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
  CHECK(operations.addresses_ == std::vector<std::string>{"192.168.86.20"});
  CHECK(operations.start_calls_ == 0);
}

void TestLiveApIsolationFailureRetries() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  operations.addresses_ = {"192.168.86.20"};
  std::string failed_insert = FirewallCommand("ip6tables", "-i", "-I");
  operations.command_results_[failed_insert] = {1, "failed"};
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_address = "192.168.86.20";

  CHECK(recovery.Recover(Config{}, sample, 0) ==
        "hotspot forwarding isolation failed");
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("iptables", "-o"));
  CHECK(!operations.FirewallRulePresent("ip6tables", "-i"));
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-D")));
  CHECK(operations.start_calls_ == 0);

  operations.command_results_.erase(failed_insert);
  CHECK(recovery.Recover(Config{}, sample, 10) ==
        "hotspot has externally managed address");
  CHECK(operations.FirewallRulePresent("ip6tables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-D")));
  CHECK(operations.addresses_ == std::vector<std::string>{"192.168.86.20"});
  CHECK(operations.start_calls_ == 0);
}

void TestMatchingExternalAddressIsNotAdopted() {
  FakeClock clock;
  FakeWireless operations;
  operations.addresses_ = {"192.168.86.1"};
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_address = "192.168.86.1";
  recovery.Recover(Config{}, sample, 0);
  CHECK(operations.start_calls_ == 0);
  CHECK(!operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan0"));
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
}

void TestMatchingExternalAddressIsNotDeleted() {
  FakeClock clock;
  FakeWireless operations;
  operations.addresses_ = {"192.168.86.1"};
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  operations.ipv6_available_ = true;
  for (const std::string& tool :
       {std::string("iptables"), std::string("ip6tables")}) {
    for (const std::string& direction :
         {std::string("-i"), std::string("-o")}) {
      operations.firewall_rules_.push_back(
          FirewallCommand(tool, direction, "-C"));
    }
  }
  CHECK(recovery.StopHotspot(Config{}));
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
  CHECK(operations.addresses_ == std::vector<std::string>{"192.168.86.1"});
  for (const std::string& tool :
       {std::string("iptables"), std::string("ip6tables")}) {
    for (const std::string& direction :
         {std::string("-i"), std::string("-o")}) {
      CHECK(operations.FirewallRulePresent(tool, direction));
    }
  }
}

void TestSameBootReconstruction() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery original(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(original.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") !=
        std::string::npos);

  operations.dhcp_running_ = false;
  operations.dhcp_network_.clear();
  operations.commands_.clear();
  WirelessRecovery restored(operations, clock, storage);
  sample.hotspot_address = "192.168.86.1";
  CHECK(restored.Recover(Config{}, sample, 10) == "hotspot DHCP requested");
  CHECK(restored.GetMode() == Mode::kHotspot);
  CHECK(operations.dhcp_network_ == "192.168.86.1/24");
  CHECK(!operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan0"));
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
  CHECK(restored.StopHotspot(Config{}));
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
}

void TestInvalidOwnershipRecordsStayExternal() {
  std::vector<std::string> records{
      "", "not a valid record",
      OwnershipRecord("other-boot", "wlan0", "192.168.86.1/24"),
      OwnershipRecord("boot-a", "wlan1", "192.168.86.1/24"),
      OwnershipRecord("boot-a", "wlan0", "192.168.87.1/24")};
  for (const std::string& record : records) {
    FakeClock clock;
    FakeWireless operations;
    operations.interface_addresses_ = {{"wlan0", {"192.168.86.1"}},
                                       {"wlan1", {}}};
    FakeStorage storage;
    storage.files_[kBootIdPath] = "boot-a\n";
    if (!record.empty()) storage.files_[kOwnershipPath] = record;
    WirelessRecovery recovery(operations, clock, storage);
    Observation sample = HotspotSample();
    sample.hotspot_address = "192.168.86.1";
    recovery.Recover(Config{}, sample, 0);
    CHECK(operations.start_calls_ == 0);
    CHECK(operations.interface_addresses_["wlan0"] ==
          std::vector<std::string>{"192.168.86.1"});
    CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
  }
}

void TestOwnershipMetadataRetry() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  storage.write_result_ = false;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) ==
        "hotspot ownership record write failed");
  CHECK(operations.dhcp_running_);
  CHECK(operations.dhcp_network_ == "192.168.86.1/24");
  CHECK(storage.files_.count(kOwnershipPath) == 0);

  storage.write_result_ = true;
  sample.hotspot_address = "192.168.86.1";
  CHECK(recovery.Recover(Config{}, sample, 10).empty());
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") !=
        std::string::npos);
  CHECK(operations.start_calls_ == 1);
  CHECK(operations.stop_calls_ == 0);
}

void TestAddressCleanupFailureRetries() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");

  operations.addresses_.push_back("192.168.86.20");
  sample.hotspot_address = "192.168.86.20";
  std::string deletion = "/system/bin/ip addr del 192.168.86.1/24 dev wlan0";
  operations.command_results_[deletion] = {1, "failed"};
  CHECK(recovery.Recover(Config{}, sample, 10) ==
        "hotspot managed address cleanup failed");
  CHECK(std::find(operations.addresses_.begin(), operations.addresses_.end(),
                  "192.168.86.1") != operations.addresses_.end());
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") !=
        std::string::npos);

  operations.command_results_.erase(deletion);
  CHECK(recovery.Recover(Config{}, sample, 20) ==
        "hotspot has externally managed address");
  CHECK(operations.addresses_ == std::vector<std::string>{"192.168.86.20"});
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") ==
        std::string::npos);
}

void TestFirewallCleanupFailureRetries() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot requested");

  std::string deletion = FirewallCommand("iptables", "-i", "-D");
  operations.command_results_[deletion] = {2, "failed"};
  CHECK(!recovery.StopHotspot(Config{}));
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(storage.files_[kOwnershipPath].find("iptables wlan0 -i") !=
        std::string::npos);

  operations.command_results_.erase(deletion);
  CHECK(recovery.StopHotspot(Config{}));
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
  CHECK(storage.files_[kOwnershipPath].find("iptables wlan0 -i") ==
        std::string::npos);
}

void TestStationOutcomeControlsRetry() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample;
  sample.ready = true;
  sample.sessions = Sessions::kIdle;
  std::string band_command =
      "/vendor/bin/wpa_cli -i wlan0 set freq_list "
      "2412 2417 2422 2427 2432 2437 2442 2447 2452 2457 2462 2467 2472 2484";

  CHECK(recovery.Recover(Config{}, sample, 0) ==
        "station requested; band restriction unconfirmed");
  CHECK(recovery.Recover(Config{}, sample, 10) ==
        "station requested; band restriction unconfirmed");
  CHECK(std::count(operations.commands_.begin(), operations.commands_.end(),
                   band_command) == 2);

  operations.command_results_[band_command] = {0, "OK"};
  CHECK(recovery.Recover(Config{}, sample, 20) == "2.4 GHz station requested");
  CHECK(recovery.Recover(Config{}, sample, 30).empty());
  CHECK(std::count(operations.commands_.begin(), operations.commands_.end(),
                   band_command) == 3);
}
Observation InactiveSample() {
  Observation sample;
  sample.ready = true;
  sample.dhcp = true;
  sample.wifi_healthy = true;
  sample.sessions = Sessions::kIdle;
  return sample;
}

void TestRestartDirectStopReconcilesOwnership() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery original(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_interface = "wlan1";
  CHECK(original.Recover(Config{}, sample, 0) == "hotspot DHCP requested");

  operations.interface_addresses_ = {{"wlan1", {"192.168.86.1"}},
                                     {"wlan0", {"192.168.86.1"}}};
  operations.addresses_.clear();
  operations.firewall_rules_.push_back(
      FirewallCommand("iptables", "-i", "-C", "wlan0"));
  WirelessRecovery restored(operations, clock, storage);
  CHECK(restored.StopHotspot(Config{}));
  CHECK(!operations.FirewallRulePresent("iptables", "-i", "wlan1"));
  CHECK(operations.FirewallRulePresent("iptables", "-i", "wlan0"));
  CHECK(operations.interface_addresses_["wlan1"].empty());
  CHECK(operations.interface_addresses_["wlan0"] ==
        std::vector<std::string>{"192.168.86.1"});
  CHECK(operations.Ran(FirewallCommand("iptables", "-i", "-D", "wlan1")));
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-D", "wlan0")));
  CHECK(storage.files_[kOwnershipPath].find("wlan1") == std::string::npos);
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") ==
        std::string::npos);
}

void TestRestartStopReconcilesFailuresAndMissingAddress() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery original(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(original.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  WirelessRecovery restored(operations, clock, storage);

  std::string deletion = "/system/bin/ip addr del 192.168.86.1/24 dev wlan0";
  operations.command_results_[deletion] = {1, "failed"};
  CHECK(!restored.StopHotspot(Config{}));
  CHECK(operations.addresses_ == std::vector<std::string>{"192.168.86.1"});
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") !=
        std::string::npos);

  operations.command_results_.erase(deletion);
  operations.addresses_.clear();
  CHECK(restored.StopHotspot(Config{}));
  CHECK(storage.files_[kOwnershipPath].find("192.168.86.1/24") ==
        std::string::npos);
}

void TestInactiveRollbackRetriesAfterSsh() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  std::string start_ap =
      "/system/bin/cmd wifi start-softap RK3566-Field wpa2 "
      "field-test-password -b 2";
  operations.command_results_[start_ap] = {1, "failed"};
  operations.after_command_ = [&](const std::string& command) {
    if (command == start_ap) operations.sessions_idle_ = false;
  };
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot request failed");
  CHECK(operations.FirewallRulePresent("iptables", "-i"));

  operations.after_command_ = nullptr;
  operations.sessions_idle_ = true;
  WirelessRecovery restored(operations, clock, storage);
  restored.Recover(Config{}, InactiveSample(), 60);
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
  CHECK(!operations.FirewallRulePresent("ip6tables", "-o"));
}

void TestInactiveRollbackRetriesAfterDeleteFailure() {
  FakeClock clock;
  FakeWireless operations;
  std::string start_ap =
      "/system/bin/cmd wifi start-softap RK3566-Field wpa2 "
      "field-test-password -b 2";
  operations.command_results_[start_ap] = {1, "failed"};
  std::string deletion = FirewallCommand("iptables", "-i", "-D");
  operations.command_results_[deletion] = {2, "failed"};
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot request failed");
  CHECK(operations.FirewallRulePresent("iptables", "-i"));

  operations.command_results_.erase(deletion);
  recovery.Recover(Config{}, InactiveSample(), 60);
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
}

void TestSuccessfulStartKeepsIsolationWhileInactive() {
  FakeClock clock;
  FakeWireless operations;
  operations.ipv6_available_ = true;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot requested");
  WirelessRecovery restored(operations, clock, storage);
  restored.Recover(Config{}, InactiveSample(), 46);
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
  CHECK(!operations.Ran(FirewallCommand("iptables", "-i", "-D")));
}

void TestLiveApRetainsFormerPendingIsolation() {
  FakeClock clock;
  FakeWireless operations;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  std::string start_ap =
      "/system/bin/cmd wifi start-softap RK3566-Field wpa2 "
      "field-test-password -b 2";
  operations.command_results_[start_ap] = {1, "failed"};
  operations.after_command_ = [&](const std::string& command) {
    if (command == start_ap) operations.sessions_idle_ = false;
  };
  FakeStorage storage;
  WirelessRecovery recovery(operations, clock, storage);
  CHECK(RequestHotspot(recovery) == "hotspot request failed");
  operations.after_command_ = nullptr;
  operations.sessions_idle_ = true;

  operations.addresses_ = {"192.168.86.20"};
  Observation live = HotspotSample();
  live.hotspot_address = "192.168.86.20";
  recovery.Recover(Config{}, live, 60);
  recovery.Recover(Config{}, InactiveSample(), 61);
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
}

void TestInterfaceTransitionRetainsOldAddressOnFailure() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery original(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_interface = "wlan1";
  CHECK(original.Recover(Config{}, sample, 0) == "hotspot DHCP requested");

  operations.interface_addresses_ = {{"wlan1", {"192.168.86.1"}},
                                     {"wlan2", {}}};
  operations.addresses_.clear();
  std::string deletion = "/system/bin/ip addr del 192.168.86.1/24 dev wlan1";
  operations.command_results_[deletion] = {1, "failed"};
  WirelessRecovery restored(operations, clock, storage);
  Observation next = HotspotSample();
  next.hotspot_interface = "wlan2";
  restored.Recover(Config{}, next, 0);
  CHECK(!operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan2"));
  CHECK(operations.interface_addresses_["wlan1"] ==
        std::vector<std::string>{"192.168.86.1"});
  CHECK(storage.files_[kOwnershipPath].find("wlan1") != std::string::npos);

  operations.command_results_.erase(deletion);
  restored.Recover(Config{}, next, 10);
  CHECK(operations.interface_addresses_["wlan1"].empty());
  CHECK(operations.interface_addresses_["wlan2"] ==
        std::vector<std::string>{"192.168.86.1"});
  CHECK(storage.files_[kOwnershipPath].find("wlan2") != std::string::npos);
}

void TestInvalidOwnedRecordsRejectHostAndInterface() {
  struct InvalidRecord {
    std::string interface;
    std::string cidr;
    std::string address;
  };
  const std::vector<InvalidRecord> records{
      {"wlan0", "192.168.86.1/32", "192.168.86.1"},
      {"wlan0", "192.168.86.0/24", "192.168.86.0"},
      {"wlan0", "192.168.86.255/24", "192.168.86.255"},
      {"wlan0", "8.8.8.8/24", "8.8.8.8"},
      {"bad/if", "192.168.86.1/24", "192.168.86.1"}};
  for (const InvalidRecord& record : records) {
    FakeClock clock;
    FakeWireless operations;
    operations.addresses_ = {record.address};
    FakeStorage storage;
    storage.files_[kBootIdPath] = "boot-a\n";
    storage.files_[kOwnershipPath] =
        OwnershipRecord("boot-a", record.interface, record.cidr);
    WirelessRecovery recovery(operations, clock, storage);
    Observation sample = HotspotSample();
    sample.hotspot_interface = record.interface;
    sample.hotspot_address = record.address;
    recovery.Recover(Config{}, sample, 0);
    CHECK(operations.start_calls_ == 0);
    CHECK(recovery.StopHotspot(Config{}));
    CHECK(operations.addresses_ == std::vector<std::string>{record.address});
  }
}
void TestStopRuleFailureRetriesThroughInactiveRecover() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  operations.firewall_rules_.push_back(
      FirewallCommand("ip6tables", "-o", "-C"));
  std::string deletion = FirewallCommand("iptables", "-i", "-D");
  operations.command_results_[deletion] = {2, "failed"};

  CHECK(!recovery.StopHotspot(Config{}));
  CHECK(storage.files_[kOwnershipPath].find("iptables wlan0 -i pending") !=
        std::string::npos);
  CHECK(operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));

  operations.command_results_.erase(deletion);
  WirelessRecovery restored(operations, clock, storage);
  restored.Recover(Config{}, InactiveSample(), 60);
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
  CHECK(storage.files_[kOwnershipPath].find("iptables wlan0 -i") ==
        std::string::npos);
}

void TestStopSessionDeferralRetriesThroughInactiveRecover() {
  FakeClock clock;
  FakeWireless operations;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  operations.interface_addresses_ = {{"wlan0", {"192.168.86.1"}},
                                     {"wlan9", {"192.168.86.1"}}};
  operations.addresses_.clear();
  operations.firewall_rules_.push_back(
      FirewallCommand("ip6tables", "-o", "-C"));
  operations.after_command_ = [&](const std::string& command) {
    if (command == "/system/bin/cmd wifi stop-softap") {
      operations.sessions_idle_ = false;
    }
  };

  CHECK(!recovery.StopHotspot(Config{}));
  CHECK(storage.files_[kOwnershipPath].find("address-cleanup") !=
        std::string::npos);
  CHECK(storage.files_[kOwnershipPath].find("iptables wlan0 -i pending") !=
        std::string::npos);
  CHECK(operations.interface_addresses_["wlan0"] ==
        std::vector<std::string>{"192.168.86.1"});

  operations.after_command_ = nullptr;
  operations.sessions_idle_ = true;
  WirelessRecovery restored(operations, clock, storage);
  restored.Recover(Config{}, InactiveSample(), 60);
  CHECK(operations.interface_addresses_["wlan0"].empty());
  CHECK(operations.interface_addresses_["wlan9"] ==
        std::vector<std::string>{"192.168.86.1"});
  CHECK(!operations.FirewallRulePresent("iptables", "-i"));
  CHECK(operations.FirewallRulePresent("ip6tables", "-o"));
}

void TestTransitionDhcpStopFailurePreventsReplacement() {
  FakeClock clock;
  FakeWireless operations;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_interface = "wlan1";
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  operations.interface_addresses_ = {{"wlan1", {"192.168.86.1"}},
                                     {"wlan2", {}}};
  operations.addresses_.clear();
  operations.stop_result_ = false;

  Observation next = HotspotSample();
  next.hotspot_interface = "wlan2";
  recovery.Recover(Config{}, next, 10);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan1"));
  CHECK(!operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan2"));
  CHECK(operations.interface_addresses_["wlan1"] ==
        std::vector<std::string>{"192.168.86.1"});
  CHECK(operations.interface_addresses_["wlan2"].empty());
  CHECK(operations.dhcp_running_);
  CHECK(operations.dhcp_network_ == "192.168.86.1/24");
  CHECK(storage.files_[kOwnershipPath].find("wlan1") != std::string::npos);
}

void TestTransitionDhcpStopSessionChangePreventsReplacement() {
  FakeClock clock;
  FakeWireless operations;
  operations.operation_driven_sessions_ = true;
  operations.sessions_idle_ = true;
  FakeStorage storage;
  storage.files_[kBootIdPath] = "boot-a\n";
  WirelessRecovery recovery(operations, clock, storage);
  Observation sample = HotspotSample();
  sample.hotspot_interface = "wlan1";
  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP requested");
  operations.interface_addresses_ = {{"wlan1", {"192.168.86.1"}},
                                     {"wlan2", {}}};
  operations.addresses_.clear();
  operations.after_dhcp_stop_ = [&]() { operations.sessions_idle_ = false; };

  Observation next = HotspotSample();
  next.hotspot_interface = "wlan2";
  recovery.Recover(Config{}, next, 10);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan1"));
  CHECK(!operations.Ran("/system/bin/ip addr add 192.168.86.1/24 dev wlan2"));
  CHECK(operations.interface_addresses_["wlan1"] ==
        std::vector<std::string>{"192.168.86.1"});
  CHECK(storage.files_[kOwnershipPath].find("wlan1") != std::string::npos);
}
}  // namespace

int RunSelectedRegression(const std::string& name) {
  struct Regression {
    const char* name;
    void (*run)();
  };
  static const Regression kRegressions[] = {
      {"alternate-network", TestAlternateSubnetRemainsStable},
      {"firewall-insert-failure",
       TestFirewallInsertFailurePreservesPreexistingRules},
      {"firewall-ap-failure", TestFirewallApFailurePreservesPreexistingRules},
      {"ssh-after-isolation",
       TestFirewallRollbackDefersAfterIsolationSessionChange},
      {"ssh-after-ap-failure",
       TestFirewallRollbackDefersAfterApCommandSessionChange},
      {"ssh-before-address-delete",
       TestSessionChangeDuringDhcpStopPreventsAddressDelete},
      {"ssh-before-address-add",
       TestSessionChangeDuringFirewallPreventsAddressAdd},
      {"external-isolation", TestExternalAddressReceivesForwardingIsolation},
      {"live-ap-isolation-retry", TestLiveApIsolationFailureRetries},
      {"matching-external-adoption", TestMatchingExternalAddressIsNotAdopted},
      {"matching-external-deletion", TestMatchingExternalAddressIsNotDeleted},
      {"same-boot-reconstruction", TestSameBootReconstruction},
      {"invalid-ownership-records", TestInvalidOwnershipRecordsStayExternal},
      {"metadata-retry", TestOwnershipMetadataRetry},
      {"address-cleanup-retry", TestAddressCleanupFailureRetries},
      {"firewall-cleanup-retry", TestFirewallCleanupFailureRetries},
      {"station-retry", TestStationOutcomeControlsRetry},
      {"restart-direct-stop", TestRestartDirectStopReconcilesOwnership},
      {"restart-stop-reconcile-failures",
       TestRestartStopReconcilesFailuresAndMissingAddress},
      {"inactive-rollback-ssh", TestInactiveRollbackRetriesAfterSsh},
      {"inactive-rollback-delete-failure",
       TestInactiveRollbackRetriesAfterDeleteFailure},
      {"successful-start-inactive",
       TestSuccessfulStartKeepsIsolationWhileInactive},
      {"live-ap-pending-isolation", TestLiveApRetainsFormerPendingIsolation},
      {"interface-transition-address-failure",
       TestInterfaceTransitionRetainsOldAddressOnFailure},
      {"invalid-owned-records", TestInvalidOwnedRecordsRejectHostAndInterface},
      {"stop-rule-failure-inactive-retry",
       TestStopRuleFailureRetriesThroughInactiveRecover},
      {"stop-session-deferral-inactive-retry",
       TestStopSessionDeferralRetriesThroughInactiveRecover},
      {"transition-dhcp-stop-failure",
       TestTransitionDhcpStopFailurePreventsReplacement},
      {"transition-dhcp-stop-session",
       TestTransitionDhcpStopSessionChangePreventsReplacement},
  };
  for (const Regression& regression : kRegressions) {
    if (name == regression.name) {
      regression.run();
      return 0;
    }
  }
  std::fprintf(stderr, "unknown regression: %s\n", name.c_str());
  return 2;
}

int main(int argc, char** argv) {
  if (argc == 2) return RunSelectedRegression(argv[1]);
  if (argc != 1) {
    std::fprintf(stderr, "usage: workflow-test [regression-name]\n");
    return 2;
  }
  TestWirelessExternalAddressPrecedence();
  TestWirelessFreshSessionCheck();
  TestWirelessStopFailure();
  TestWirelessDhcpWorkflow();
  TestStopHotspotOrdering();
  TestSshSupervision();
  TestConfigurationCoordination();
  TestInitialConfiguration();
  TestStatusCompatibility();
  TestAlternateSubnetRemainsStable();
  TestFirewallInsertFailurePreservesPreexistingRules();
  TestFirewallApFailurePreservesPreexistingRules();
  TestFirewallRollbackDefersAfterIsolationSessionChange();
  TestFirewallRollbackDefersAfterApCommandSessionChange();
  TestSessionChangeDuringDhcpStopPreventsAddressDelete();
  TestSessionChangeDuringFirewallPreventsAddressAdd();
  TestExternalAddressReceivesForwardingIsolation();
  TestLiveApIsolationFailureRetries();
  TestMatchingExternalAddressIsNotAdopted();
  TestMatchingExternalAddressIsNotDeleted();
  TestSameBootReconstruction();
  TestInvalidOwnershipRecordsStayExternal();
  TestOwnershipMetadataRetry();
  TestAddressCleanupFailureRetries();
  TestFirewallCleanupFailureRetries();
  TestStationOutcomeControlsRetry();
  TestRestartDirectStopReconcilesOwnership();
  TestRestartStopReconcilesFailuresAndMissingAddress();
  TestInactiveRollbackRetriesAfterSsh();
  TestInactiveRollbackRetriesAfterDeleteFailure();
  TestSuccessfulStartKeepsIsolationWhileInactive();
  TestLiveApRetainsFormerPendingIsolation();
  TestInterfaceTransitionRetainsOldAddressOnFailure();
  TestInvalidOwnedRecordsRejectHostAndInterface();
  TestStopRuleFailureRetriesThroughInactiveRecover();
  TestStopSessionDeferralRetriesThroughInactiveRecover();
  TestTransitionDhcpStopFailurePreventsReplacement();
  TestTransitionDhcpStopSessionChangePreventsReplacement();
}
