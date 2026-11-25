#include <algorithm>
#include <cstdio>
#include <cstdlib>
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

class FakeWireless final : public WirelessOperations {
 public:
  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned /*timeout_ms*/ = 3000) override {
    std::string command = Joined(arguments);
    commands_.push_back(command);
    if (command.find(" route show ") != std::string::npos) return routes_;
    return command_result_;
  }
  std::string ReadFile(const std::string& path,
                       size_t /*limit*/ = 8192) override {
    auto found = files_.find(path);
    return found == files_.end() ? "" : found->second;
  }
  std::vector<std::string> InterfaceAddresses(const std::string&) override {
    return addresses_;
  }
  std::string ReadHotspotCredential() override { return credential_; }
  bool SessionsIdle() override {
    ++safe_calls_;
    if (safe_calls_ > safety_.size()) return safety_.back();
    return safety_[safe_calls_ - 1];
  }
  bool Ipv6Available() override { return false; }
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
    return true;
  }

  bool stop_result_ = true;
  bool Ran(const std::string& command) const {
    return std::find(commands_.begin(), commands_.end(), command) !=
           commands_.end();
  }

  std::vector<std::string> commands_;
  std::map<std::string, std::string> files_;
  std::vector<std::string> addresses_;
  std::string credential_ = "field-test-password";
  std::vector<bool> safety_{true};
  size_t safe_calls_ = 0;
  CommandResult routes_{0, {}};
  CommandResult command_result_{0, {}};
  bool dhcp_running_ = false;
  std::string dhcp_network_;
  std::string dhcp_arguments_;
  bool launch_result_ = true;
  int start_calls_ = 0;
  int stop_calls_ = 0;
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
  operations.addresses_ = {"192.168.86.1", "192.168.86.20"};
  operations.dhcp_running_ = true;
  operations.dhcp_network_ = "192.168.86.1/24";
  operations.safety_ = {false};
  WirelessRecovery recovery(operations, clock);
  Observation sample = HotspotSample();
  sample.hotspot_address = "192.168.86.20";

  CHECK(recovery.Recover(Config{}, sample, 0) ==
        "hotspot DHCP change deferred by SSH");
  CHECK(operations.stop_calls_ == 0);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));

  operations.safety_ = {true};
  operations.safe_calls_ = 0;
  operations.stop_result_ = false;
  CHECK(recovery.Recover(Config{}, sample, 10) == "hotspot DHCP stop failed");
  CHECK(operations.stop_calls_ == 1);
  CHECK(operations.dhcp_running_);
  CHECK(!operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));

  operations.stop_result_ = true;
  CHECK(recovery.Recover(Config{}, sample, 20) ==
        "hotspot has externally managed address");
  CHECK(operations.stop_calls_ == 2);
  CHECK(operations.Ran("/system/bin/ip addr del 192.168.86.1/24 dev wlan0"));
  CHECK(operations.start_calls_ == 0);
}

void TestWirelessFreshSessionCheck() {
  FakeClock clock;
  FakeWireless operations;
  WirelessRecovery recovery(operations, clock);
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
  operations.addresses_ = {"192.168.86.1"};
  operations.dhcp_running_ = true;
  operations.dhcp_network_ = "192.168.87.1/24";
  operations.stop_result_ = false;
  WirelessRecovery recovery(operations, clock);
  Observation sample = HotspotSample();
  sample.hotspot_address = "192.168.86.1";

  CHECK(recovery.Recover(Config{}, sample, 0) == "hotspot DHCP stop failed");
  CHECK(operations.dhcp_running_);
  CHECK(operations.dhcp_network_ == "192.168.87.1/24");
  CHECK(operations.start_calls_ == 0);

  operations.stop_result_ = true;
  CHECK(recovery.Recover(Config{}, sample, 10) == "hotspot DHCP requested");
  CHECK(operations.start_calls_ == 1);
  CHECK(operations.dhcp_network_ == "192.168.86.1/24");
}

void TestWirelessDhcpWorkflow() {
  FakeClock clock;
  FakeWireless operations;
  WirelessRecovery recovery(operations, clock);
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
  WirelessRecovery recovery(operations, clock);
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
  WirelessRecovery wireless(wireless_operations, clock);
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
  WirelessRecovery wireless(wireless_operations, clock);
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
}  // namespace

int main() {
  TestWirelessExternalAddressPrecedence();
  TestWirelessFreshSessionCheck();
  TestWirelessStopFailure();
  TestWirelessDhcpWorkflow();
  TestStopHotspotOrdering();
  TestSshSupervision();
  TestConfigurationCoordination();
  TestInitialConfiguration();
  TestStatusCompatibility();
}
