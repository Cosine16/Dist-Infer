#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <map>
#include <string>
#include <vector>

#include "lease.hpp"
#include "wired_recovery.hpp"

#define CHECK(expr)                                           \
  do {                                                        \
    if (!(expr)) {                                            \
      std::fprintf(stderr, "line %d: %s\n", __LINE__, #expr); \
      std::exit(1);                                           \
    }                                                         \
  } while (false)

namespace {
const std::string kOfferPath = std::string(kStateDirectory) + "wired.offer";
const std::string kOwnedPath = std::string(kStateDirectory) + "wired.owned";

std::string Joined(const std::vector<std::string>& arguments) {
  std::string result;
  for (const auto& argument : arguments) {
    if (!result.empty()) result += " ";
    result += argument;
  }
  return result;
}

class FakeEffects final : public WiredLeaseEffects {
 public:
  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned /*timeout_ms*/ = 3000) override {
    std::string command = Joined(arguments);
    commands_.push_back(command);
    if (FailedCommand(command)) return {1, {}};
    if (command == "/system/bin/ip -o -4 addr show dev eth0") {
      return {0, address_.empty() ? "" : "inet " + address_};
    }
    if (command == "/system/bin/ip -4 route show table main default dev eth0") {
      return {0, routes_};
    }
    if (command.find("/system/bin/busybox arping ") == 0) return probe_result_;
    return {0, {}};
  }
  std::string ReadFile(const std::string& path) override {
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
  int64_t SecondsNow() override { return now_; }
  bool SessionsIdle() override {
    ++safe_calls_;
    if (safe_calls_ > safety_.size()) return safety_.back();
    return safety_[safe_calls_ - 1];
  }
  std::string HookExecutable() override { return hook_; }
  bool HasDhcpClient() override { return has_client_; }
  bool LaunchDhcp(const std::string&, const std::string&) override {
    ++launch_calls_;
    has_client_ = launch_result_;
    return launch_result_;
  }
  bool DhcpClientExited() override {
    if (exited_) has_client_ = false;
    return exited_;
  }
  bool StopDhcpClient() override {
    if (has_client_) ++stop_calls_;
    if (!stop_result_) return false;
    has_client_ = false;
    return true;
  }
  bool UpdateDns(const std::string& names) override {
    ++dns_calls_;
    dns_ = names;
    return dns_result_;
  }
  bool EthernetInterfaceExists(const std::string&) override {
    return interface_exists_;
  }
  std::vector<std::string> InterfaceAddresses(const std::string&) override {
    return interface_addresses_;
  }
  bool Ran(const std::string& command) const {
    return std::find(commands_.begin(), commands_.end(), command) !=
           commands_.end();
  }
  int Count(const std::string& command) const {
    return static_cast<int>(
        std::count(commands_.begin(), commands_.end(), command));
  }

  std::map<std::string, std::string> files_;
  std::vector<std::string> commands_;
  std::vector<std::string> failed_commands_;
  std::vector<bool> safety_{true};
  size_t safe_calls_ = 0;
  std::string address_;
  std::string routes_;
  std::string hook_ = "/data/vendor/field-network/bin/field-networkd";
  bool write_result_ = true;
  int write_attempts_ = 0;
  bool dns_result_ = true;
  int dns_calls_ = 0;
  std::string dns_;
  int64_t now_ = 100;
  bool launch_result_ = false;
  bool has_client_ = false;
  int launch_calls_ = 0;
  bool exited_ = false;
  int stop_calls_ = 0;
  bool stop_result_ = true;
  bool interface_exists_ = true;
  std::vector<std::string> interface_addresses_;
  CommandResult probe_result_{0, "Received 0"};

 private:
  bool FailedCommand(const std::string& command) const {
    return std::find(failed_commands_.begin(), failed_commands_.end(),
                     command) != failed_commands_.end();
  }
};

void StartClient(FakeEffects& effects, WiredLease& lease, const Config& config,
                 const Observation& sample) {
  effects.launch_result_ = true;
  CHECK(lease.Tick(config, sample, effects) == "wired DHCP requested");
  effects.commands_.clear();
  effects.safety_ = {true};
  effects.safe_calls_ = 0;
  effects.now_ = 101;
  effects.files_[kOfferPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8\n";
}
void TestStopFailure() {
  Config config;
  Observation sample;
  sample.carrier = true;
  sample.sessions = Sessions::kIdle;
  FakeEffects effects;
  WiredLease lease;
  StartClient(effects, lease, config, sample);
  effects.files_[kOwnedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  effects.address_ = "192.168.137.10/24";
  effects.routes_ = "default via 192.168.137.1 dev eth0";
  effects.stop_result_ = false;

  CHECK(!lease.Release(config, effects));
  CHECK(effects.stop_calls_ == 1);
  CHECK(effects.has_client_);
  CHECK(effects.commands_.empty());
  CHECK(effects.files_.count(kOfferPath) == 1);
  CHECK(effects.files_.count(kOwnedPath) == 1);

  effects.stop_result_ = true;
  CHECK(lease.Release(config, effects));
  CHECK(!effects.has_client_);
  CHECK(effects.files_.count(kOfferPath) == 0);
  CHECK(effects.files_.count(kOwnedPath) == 0);
  CHECK(effects.Ran("/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
}

void TestWiredRecovery() {
  Config config;
  Observation sample;
  sample.sessions = Sessions::kIdle;
  FakeEffects effects;
  WiredRecovery recovery(effects);
  CHECK(recovery.Recover(config, sample, 0) == "ethernet requested");
  CHECK(effects.Ran("/system/bin/ip link set dev eth0 up"));
  effects.commands_.clear();
  CHECK(recovery.Recover(config, sample, 5).empty());
  CHECK(effects.commands_.empty());

  sample.carrier = true;
  FakeEffects fallback_effects;
  fallback_effects.launch_result_ = true;
  fallback_effects.files_["/sys/class/net/eth0/carrier"] = "1";
  WiredRecovery fallback_recovery(fallback_effects);
  CHECK(fallback_recovery.Recover(config, sample, 0) == "wired DHCP requested");
  CHECK(fallback_recovery.Recover(config, sample, 45) ==
        "wired fallback assigned");
  CHECK(fallback_effects.Ran(
      "/system/bin/ip addr add 192.168.137.203/24 dev eth0"));

  FakeEffects blocked_effects;
  blocked_effects.launch_result_ = true;
  blocked_effects.files_["/sys/class/net/eth0/carrier"] = "1";
  WiredRecovery blocked_recovery(blocked_effects);
  CHECK(blocked_recovery.Recover(config, sample, 0) == "wired DHCP requested");
  blocked_effects.commands_.clear();
  blocked_effects.safety_ = {false};
  blocked_effects.safe_calls_ = 0;
  CHECK(blocked_recovery.Recover(config, sample, 45) ==
        "wired assignment deferred");
  CHECK(!blocked_effects.Ran(
      "/system/bin/ip addr add 192.168.137.203/24 dev eth0"));
}
}  // namespace

int main() {
  Config config;
  FakeEffects effects;
  effects.files_[kOwnedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  effects.address_ = "192.168.137.10/24";
  // The session becomes active after the address inventory, before address
  // deletion.
  effects.safety_ = {true, true, false};

  WiredLease lease;
  CHECK(!lease.Release(config, effects));
  CHECK(!effects.Ran("/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
  CHECK(effects.files_.count(kOwnedPath) == 1);
  CHECK(effects.safe_calls_ == 3);

  FakeEffects launch_effects;
  launch_effects.safety_ = {false};
  launch_effects.launch_result_ = true;
  Observation sample;
  sample.carrier = true;
  sample.sessions = Sessions::kIdle;
  WiredLease deferred_launch;
  CHECK(deferred_launch.Tick(config, sample, launch_effects).empty());
  CHECK(launch_effects.launch_calls_ == 0);
  CHECK(launch_effects.safe_calls_ == 1);

  FakeEffects cadence;
  cadence.launch_result_ = true;
  WiredLease client;
  CHECK(client.Tick(config, sample, cadence) == "wired DHCP requested");
  CHECK(cadence.launch_calls_ == 1);
  cadence.exited_ = true;
  cadence.now_ = 114;
  CHECK(client.Tick(config, sample, cadence).empty());
  CHECK(cadence.launch_calls_ == 1);
  cadence.exited_ = false;
  cadence.now_ = 115;
  CHECK(client.Tick(config, sample, cadence) == "wired DHCP requested");
  CHECK(cadence.launch_calls_ == 2);

  sample.dhcp = true;
  FakeEffects android_dhcp;
  android_dhcp.routes_ = "default via 192.168.137.1 dev eth0";
  android_dhcp.launch_result_ = true;
  WiredLease android_client;
  CHECK(android_client.Tick(config, sample, android_dhcp).empty());
  CHECK(android_dhcp.launch_calls_ == 0);

  android_dhcp.files_[kOwnedPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  android_dhcp.now_ = 115;
  CHECK(android_client.Tick(config, sample, android_dhcp) ==
        "wired DHCP requested");
  CHECK(android_dhcp.launch_calls_ == 1);

  for (auto sessions : {Sessions::kActive, Sessions::kUnknown}) {
    FakeEffects blocked;
    blocked.launch_result_ = true;
    sample.sessions = sessions;
    WiredLease blocked_client;
    CHECK(blocked_client.Tick(config, sample, blocked).empty());
    CHECK(blocked.launch_calls_ == 0);
  }
  sample.sessions = Sessions::kIdle;
  sample.dhcp = false;

  FakeEffects failed_launch;
  WiredLease failed_client;
  CHECK(failed_client.Tick(config, sample, failed_launch) ==
        "wired DHCP client launch failed");
  CHECK(failed_launch.launch_calls_ == 1);

  FakeEffects missing_hook;
  missing_hook.hook_.clear();
  WiredLease missing_hook_client;
  CHECK(missing_hook_client.Tick(config, sample, missing_hook) ==
        "DHCP hook path unavailable");
  CHECK(missing_hook.launch_calls_ == 0);

  FakeEffects address_effects;
  WiredLease address_client;
  StartClient(address_effects, address_client, config, sample);
  address_effects.safety_ = {true, false};
  CHECK(address_client.Tick(config, sample, address_effects).empty());
  CHECK(!address_effects.Ran(
      "/system/bin/ip addr add 192.168.137.10/24 dev eth0"));
  CHECK(address_effects.files_.count(kOwnedPath) == 0);
  CHECK(address_effects.safe_calls_ == 2);

  FakeEffects route_effects;
  WiredLease route_client;
  StartClient(route_effects, route_client, config, sample);
  route_effects.address_ = "192.168.137.10/24";
  route_effects.safety_ = {true, false};
  CHECK(route_client.Tick(config, sample, route_effects).empty());
  CHECK(!route_effects.Ran(
      "/system/bin/ip route add default via 192.168.137.1 dev eth0 src "
      "192.168.137.10 proto 186 metric 42700"));
  CHECK(route_effects.files_.count(kOwnedPath) == 0);
  CHECK(route_effects.safe_calls_ == 2);

  const std::string kAddressAdd =
      "/system/bin/ip addr add 192.168.137.10/24 dev eth0";
  const std::string kRouteAdd =
      "/system/bin/ip route add default via 192.168.137.1 dev eth0 src "
      "192.168.137.10 proto 186 "
      "metric 42700";
  FakeEffects apply_effects;
  WiredLease apply_client;
  StartClient(apply_effects, apply_client, config, sample);
  CHECK(apply_client.Tick(config, sample, apply_effects) ==
        "wired DHCP lease applied");
  CHECK(apply_effects.Ran(kAddressAdd));
  CHECK(apply_effects.Ran(kRouteAdd));
  CHECK(apply_effects.files_[kOwnedPath] ==
        "eth0\n192.168.137.10/24\n192.168.137.1\n\n");
  CHECK(apply_effects.dns_ == "1.1.1.1 8.8.8.8");

  apply_effects.address_ = "192.168.137.10/24";
  apply_effects.routes_ = "default via 192.168.137.1 dev eth0";
  apply_effects.now_ = 102;
  auto writes = apply_effects.write_attempts_;
  CHECK(apply_client.Tick(config, sample, apply_effects).empty());
  CHECK(apply_effects.Count(kAddressAdd) == 1);
  CHECK(apply_effects.Count(kRouteAdd) == 1);
  CHECK(apply_effects.write_attempts_ == writes);

  FakeEffects existing_effects;
  WiredLease existing_client;
  StartClient(existing_effects, existing_client, config, sample);
  existing_effects.address_ = "192.168.137.10/24";
  existing_effects.routes_ = "default via 192.168.137.1 dev eth0";
  CHECK(existing_client.Tick(config, sample, existing_effects) ==
        "wired DHCP lease applied");
  CHECK(!existing_effects.Ran(kAddressAdd));
  CHECK(!existing_effects.Ran(kRouteAdd));
  CHECK(existing_effects.files_[kOwnedPath] == "eth0\n\n\n\n");
  existing_effects.commands_.clear();
  CHECK(existing_client.Release(config, existing_effects));
  CHECK(existing_effects.commands_.empty());
  CHECK(existing_effects.files_.count(kOwnedPath) == 0);

  FakeEffects changed_effects;
  WiredLease changed_client;
  StartClient(changed_effects, changed_client, config, sample);
  changed_effects.files_[kOwnedPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  changed_effects.files_[kOfferPath] =
      "eth0\n192.168.137.20/24\n192.168.137.2\n9.9.9.9\n";
  changed_effects.address_ = "192.168.137.10/24";
  changed_effects.routes_ = "default via 192.168.137.1 dev eth0";
  CHECK(changed_client.Tick(config, sample, changed_effects) ==
        "wired DHCP lease applied");
  CHECK(
      changed_effects.Ran("/system/bin/ip route del default via 192.168.137.1 "
                          "dev eth0 proto 186 metric 42700"));
  CHECK(changed_effects.Ran(
      "/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
  CHECK(changed_effects.Ran(
      "/system/bin/ip addr add 192.168.137.20/24 dev eth0"));
  CHECK(changed_effects.Ran(
      "/system/bin/ip route add default via 192.168.137.2 dev eth0 src "
      "192.168.137.20 proto 186 metric 42700"));
  CHECK(changed_effects.files_[kOwnedPath] ==
        "eth0\n192.168.137.20/24\n192.168.137.2\n\n");
  CHECK(changed_effects.dns_ == "9.9.9.9");

  FakeEffects cleared_effects;
  WiredLease cleared_client;
  StartClient(cleared_effects, cleared_client, config, sample);
  cleared_effects.files_[kOwnedPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  cleared_effects.files_[kOfferPath] = "eth0\n\n\n\n";
  cleared_effects.address_ = "192.168.137.10/24";
  cleared_effects.routes_ = "default via 192.168.137.1 dev eth0";
  CHECK(cleared_client.Tick(config, sample, cleared_effects).empty());
  CHECK(cleared_effects.Ran(
      "/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
  CHECK(cleared_effects.files_.count(kOwnedPath) == 0);

  FakeEffects invalid_effects;
  WiredLease invalid_client;
  StartClient(invalid_effects, invalid_client, config, sample);
  invalid_effects.files_[kOfferPath] = "eth0\nnot-a-cidr\n192.168.137.1\n\n";
  CHECK(invalid_client.Tick(config, sample, invalid_effects) ==
        "invalid DHCP offer");
  CHECK(!invalid_effects.Ran(kAddressAdd));
  CHECK(invalid_effects.files_.count(kOwnedPath) == 0);

  for (auto sessions : {Sessions::kActive, Sessions::kUnknown}) {
    FakeEffects blocked_apply;
    WiredLease blocked_client;
    StartClient(blocked_apply, blocked_client, config, sample);
    blocked_apply.safety_ = {false};
    Observation active_sample = sample;
    active_sample.sessions = sessions;
    CHECK(blocked_client.Tick(config, active_sample, blocked_apply).empty());
    CHECK(!blocked_apply.Ran(kAddressAdd));
    CHECK(!blocked_apply.Ran(kRouteAdd));
    CHECK(blocked_apply.files_.count(kOwnedPath) == 0);

    blocked_apply.files_[kOwnedPath] =
        "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    blocked_apply.commands_.clear();
    active_sample.carrier = false;
    CHECK(blocked_client.Tick(config, active_sample, blocked_apply).empty());
    CHECK(blocked_apply.commands_.empty());
    CHECK(blocked_apply.stop_calls_ == 0);
    CHECK(blocked_apply.files_.count(kOwnedPath) == 1);
  }

  FakeEffects address_failure;
  WiredLease address_failure_client;
  StartClient(address_failure, address_failure_client, config, sample);
  address_failure.failed_commands_ = {kAddressAdd};
  CHECK(address_failure_client.Tick(config, sample, address_failure) ==
        "DHCP address failed");
  CHECK(address_failure.files_.count(kOwnedPath) == 0);
  CHECK(address_failure.dns_calls_ == 0);

  FakeEffects route_failure;
  WiredLease route_failure_client;
  StartClient(route_failure, route_failure_client, config, sample);
  route_failure.failed_commands_ = {kRouteAdd};
  CHECK(route_failure_client.Tick(config, sample, route_failure) ==
        "wired main route failed");
  CHECK(route_failure.files_[kOwnedPath] == "eth0\n192.168.137.10/24\n\n\n");
  CHECK(route_failure.dns_calls_ == 0);

  FakeEffects record_failure;
  WiredLease record_failure_client;
  StartClient(record_failure, record_failure_client, config, sample);
  record_failure.write_result_ = false;
  CHECK(record_failure_client.Tick(config, sample, record_failure) ==
        "wired lease record write failed");
  CHECK(record_failure.write_attempts_ == 1);
  CHECK(record_failure.files_.count(kOwnedPath) == 0);
  CHECK(record_failure.Ran(kAddressAdd));
  CHECK(record_failure.Ran(kRouteAdd));

  FakeEffects dns_failure;
  WiredLease dns_failure_client;
  StartClient(dns_failure, dns_failure_client, config, sample);
  dns_failure.dns_result_ = false;
  CHECK(dns_failure_client.Tick(config, sample, dns_failure) ==
        "Ubuntu DNS update failed");
  CHECK(dns_failure.files_[kOwnedPath] ==
        "eth0\n192.168.137.10/24\n192.168.137.1\n\n");
  CHECK(dns_failure.dns_calls_ == 1);

  FakeEffects delete_failure;
  WiredLease delete_failure_client;
  StartClient(delete_failure, delete_failure_client, config, sample);
  delete_failure.files_[kOwnedPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  delete_failure.address_ = "192.168.137.10/24";
  delete_failure.failed_commands_ = {
      "/system/bin/ip addr del 192.168.137.10/24 dev eth0"};
  CHECK(!delete_failure_client.Release(config, delete_failure));
  CHECK(delete_failure.files_.count(kOwnedPath) == 1);
  CHECK(delete_failure.stop_calls_ == 1);

  FakeEffects released_effects;
  WiredLease released_client;
  StartClient(released_effects, released_client, config, sample);
  released_effects.files_[kOwnedPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  released_effects.address_ = "192.168.137.10/24";
  released_effects.routes_ = "default via 192.168.137.1 dev eth0";
  Observation no_carrier = sample;
  no_carrier.carrier = false;
  CHECK(released_client.Tick(config, no_carrier, released_effects).empty());
  CHECK(released_effects.stop_calls_ == 1);
  CHECK(released_effects.files_.count(kOwnedPath) == 0);
  released_effects.commands_.clear();
  CHECK(released_client.Tick(config, no_carrier, released_effects).empty());
  CHECK(released_effects.commands_.empty());
  CHECK(released_effects.stop_calls_ == 1);

  FakeEffects unsafe_release;
  unsafe_release.safety_ = {false};
  unsafe_release.files_[kOwnedPath] =
      "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
  unsafe_release.files_[kOfferPath] = "eth0\n\n\n\n";
  WiredLease unsafe_client;
  CHECK(!unsafe_client.Release(config, unsafe_release));
  CHECK(unsafe_release.commands_.empty());
  CHECK(unsafe_release.files_.count(kOwnedPath) == 1);
  CHECK(unsafe_release.files_.count(kOfferPath) == 1);

  FakeEffects other_interface;
  other_interface.files_[kOwnedPath] =
      "wlan0\n192.168.137.10/24\n192.168.137.1\n\n";
  WiredLease other_interface_client;
  CHECK(!other_interface_client.Release(config, other_interface));
  CHECK(other_interface.commands_.empty());
  CHECK(other_interface.files_.count(kOwnedPath) == 1);
  TestStopFailure();
  TestWiredRecovery();
}
