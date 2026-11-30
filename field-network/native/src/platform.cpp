#include "platform.hpp"

#include <arpa/inet.h>
#include <dirent.h>
#include <fcntl.h>
#include <ifaddrs.h>
#include <net/if.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <unistd.h>

#include <cctype>
#include <csignal>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <map>
#include <memory>
#include <sstream>
#include <utility>

#include "network_utils.hpp"
#include "resources.hpp"

namespace {
const std::string kAndroidBinaryDirectory = "/system/bin/";

std::string FirstAddress(const std::string& interface,
                         const std::string& skip = "") {
  for (const std::string& address : InterfaceIpv4Addresses(interface)) {
    if (address != skip) return address;
  }
  return {};
}

std::string SocketAddress(const std::string& hexadecimal) {
  if (hexadecimal.size() != 8 && hexadecimal.size() != 32) return {};
  unsigned char raw[16]{};
  for (size_t index = 0; index < hexadecimal.size(); index += 8) {
    char* end = nullptr;
    std::string word = hexadecimal.substr(index, 8);
    uint32_t value = strtoul(word.c_str(), &end, 16);
    if (*end) return {};
    memcpy(raw + index / 2, &value, 4);
  }
  char text[INET6_ADDRSTRLEN]{};
  return inet_ntop(hexadecimal.size() == 8 ? AF_INET : AF_INET6, raw, text,
                   sizeof(text))
             ? text
             : "";
}

bool Authenticated(const std::map<std::string, std::string>& sockets,
                   StateStorage& storage) {
  using Directory = std::unique_ptr<DIR, int (*)(DIR*)>;
  Directory processes(opendir("/proc"), closedir);
  if (!processes) return false;
  while (dirent* entry = readdir(processes.get())) {
    if (!isdigit(entry->d_name[0])) continue;
    std::string root = "/proc/" + std::string(entry->d_name);
    std::string title = storage.ReadFile(root + "/cmdline", 4096);
    title.resize(title.find('\0') == std::string::npos ? title.size()
                                                       : title.find('\0'));
    // OpenSSH post-auth child titles include user@pts/N and user@notty.
    // Unclassified or forwarding-only connections retain the unknown safety
    // gate.
    if (title.rfind("sshd: ", 0) != 0 || title.find('@') == std::string::npos) {
      continue;
    }
    Directory descriptors(opendir((root + "/fd").c_str()), closedir);
    if (!descriptors) continue;
    while (dirent* descriptor = readdir(descriptors.get())) {
      char target[96];
      ssize_t count = readlink((root + "/fd/" + descriptor->d_name).c_str(),
                               target, sizeof(target));
      if (count > 0 && sockets.count(std::string(target, count))) return true;
    }
  }
  return false;
}

SshObservation InspectSsh(StateStorage& storage) {
  SshObservation result;
  std::map<std::string, std::string> connected;
  for (const char* path : {"/proc/net/tcp", "/proc/net/tcp6"}) {
    std::ifstream input(path);
    std::string line;
    if (!std::getline(input, line) ||
        line.find("local_address") == std::string::npos) {
      result.sessions = Sessions::kUnknown;
      return result;
    }
    while (std::getline(input, line)) {
      std::vector<std::string> words = SplitWords(line);
      if (words.size() < 10) {
        result.sessions = Sessions::kUnknown;
        return result;
      }
      size_t colon = words[1].find(':');
      if (colon == std::string::npos) {
        result.sessions = Sessions::kUnknown;
        return result;
      }
      if (words[1].substr(colon + 1) != "0016") continue;
      if (words[3] == "0A") result.listener = true;
      // Include forwarding, authentication handshakes, and tunnel sockets.
      if (words[3] == "01" || words[3] == "03") {
        std::string address = SocketAddress(words[1].substr(0, colon));
        connected.emplace("socket:[" + words[9] + "]", address);
        if (!result.local_addresses.empty()) result.local_addresses += ",";
        result.local_addresses += address;
      }
    }
    if (input.bad()) {
      result.sessions = Sessions::kUnknown;
      return result;
    }
  }
  if (!connected.empty()) {
    result.sessions = Authenticated(connected, storage) ? Sessions::kActive
                                                        : Sessions::kUnknown;
  }
  return result;
}

CommandResult RunWifiCommand(CommandRunner& commands,
                             std::vector<std::string> arguments) {
  arguments.insert(arguments.begin(),
                   {kAndroidBinaryDirectory + "cmd", "wifi"});
  return commands.Run(arguments, 5000);
}

CommandResult ReadRoutes(CommandRunner& commands) {
  return commands.Run(
      {kAndroidBinaryDirectory + "ip", "-4", "route", "show", "table", "all"});
}
}  // namespace

std::vector<std::string> InterfaceIpv4Addresses(const std::string& interface) {
  ifaddrs* raw_addresses = nullptr;
  if (getifaddrs(&raw_addresses) < 0) return {};
  std::unique_ptr<ifaddrs, decltype(&freeifaddrs)> addresses(raw_addresses,
                                                             &freeifaddrs);
  std::vector<std::string> values;
  for (ifaddrs* current = addresses.get(); current;
       current = current->ifa_next) {
    if (interface != current->ifa_name || !current->ifa_addr ||
        current->ifa_addr->sa_family != AF_INET ||
        !(current->ifa_flags & IFF_UP)) {
      continue;
    }
    uint32_t address = ntohl(
        reinterpret_cast<sockaddr_in*>(current->ifa_addr)->sin_addr.s_addr);
    if (!address || (address >> 24) == 127 || (address >> 16) == 0xa9fe)
      continue;
    values.push_back(Ipv4String(address));
  }
  return values;
}

SshObservation AndroidSshOperations::Observe() { return InspectSsh(storage_); }

bool AndroidSshOperations::SessionsIdle() {
  return InspectSsh(storage_).sessions == Sessions::kIdle;
}

CommandResult AndroidSshOperations::ReadInitServiceState() {
  return commands_.Run(
      {kAndroidBinaryDirectory + "getprop", "init.svc.rk3566_sshd"});
}

CommandResult AndroidSshOperations::RequestInitServiceStart() {
  return commands_.Run(
      {kAndroidBinaryDirectory + "setprop", "ctl.start", "rk3566_sshd"});
}

CommandResult AndroidWirelessOperations::Run(
    const std::vector<std::string>& arguments, unsigned timeout_ms) {
  return commands_.Run(arguments, timeout_ms);
}

std::string AndroidWirelessOperations::ReadFile(const std::string& path,
                                                size_t limit) {
  return storage_.ReadFile(path, limit);
}

std::vector<std::string> AndroidWirelessOperations::InterfaceAddresses(
    const std::string& interface) {
  return InterfaceIpv4Addresses(interface);
}

std::string AndroidWirelessOperations::ReadHotspotCredential() {
  std::string path = std::string(kStateDirectory) + "hotspot.psk";
  struct stat metadata {};
  if (lstat(path.c_str(), &metadata) || !S_ISREG(metadata.st_mode) ||
      metadata.st_uid != 0 || (metadata.st_mode & 0077)) {
    return {};
  }
  std::string credential = storage_.ReadFile(path, 128);
  while (!credential.empty() &&
         (credential.back() == '\r' || credential.back() == '\n')) {
    credential.pop_back();
  }
  if (credential.size() < 8 || credential.size() > 63) return {};
  for (unsigned char character : credential) {
    if (character < 32 || character > 126) return {};
  }
  return credential;
}

bool AndroidWirelessOperations::SessionsIdle() { return ssh_.SessionsIdle(); }

bool AndroidWirelessOperations::Ipv6Available() {
  return access("/proc/net/if_inet6", F_OK) == 0;
}

bool AndroidWirelessOperations::HotspotDhcpRunning(const std::string& network) {
  return hotspot_dhcp_.IsOwned() &&
         hotspot_dhcp_.Poll() == ChildState::kRunning &&
         hotspot_dhcp_network_ == network;
}

bool AndroidWirelessOperations::StartHotspotDhcp(
    const std::vector<std::string>& arguments, const std::string& network) {
  if (arguments.empty()) return false;
  std::vector<char*> argv;
  argv.reserve(arguments.size() + 1);
  for (const std::string& argument : arguments) {
    argv.push_back(const_cast<char*>(argument.c_str()));
  }
  argv.push_back(nullptr);

  pid_t parent = getpid();
  pid_t child = fork();
  if (child == 0) {
    prctl(PR_SET_PDEATHSIG, SIGTERM);
    if (getppid() != parent) _exit(1);
    UniqueFd null_descriptor(open("/dev/null", O_RDWR));
    if (null_descriptor.IsValid()) {
      dup2(null_descriptor.Get(), STDOUT_FILENO);
      dup2(null_descriptor.Get(), STDERR_FILENO);
      null_descriptor.Reset();
    }
    execv(argv[0], argv.data());
    _exit(127);
  }
  if (child < 0) return false;
  if (!hotspot_dhcp_.ReplaceWith(ChildProcess(child))) return false;
  hotspot_dhcp_network_ = network;
  return true;
}

bool AndroidWirelessOperations::StopHotspotDhcp() {
  if (!hotspot_dhcp_.Stop()) return false;
  if (!hotspot_dhcp_.ReplaceWith(ChildProcess{})) return false;
  hotspot_dhcp_network_.clear();
  return true;
}

Observation NetworkObserver::Observe(const Config& config,
                                     const SshObservation& ssh) {
  Observation observation;
  observation.sessions = ssh.sessions;
  observation.ssh_listening = ssh.listener;
  observation.session_addresses = ssh.local_addresses;

  int64_t now = clock_.SecondsNow();
  if (now - health_seconds_ >= 60) {
    health_seconds_ = now;
    CommandResult connectivity = commands_.Run(
        {kAndroidBinaryDirectory + "dumpsys", "connectivity"}, 3500);
    internet_validation_ = "unknown";
    std::istringstream networks(connectivity.output);
    std::string line;
    while (connectivity.code == 0 && std::getline(networks, line)) {
      if (line.find("NetworkAgentInfo") == std::string::npos ||
          line.find("CONNECTED/CONNECTED") == std::string::npos) {
        continue;
      }
      if (line.find("VALIDATED") != std::string::npos) {
        internet_validation_ = "validated";
        break;
      }
      internet_validation_ = "unvalidated";
    }
    tailnet_state_ = "uninstalled";
    if (access("/data/ubuntu/opt/field-tailscale/current/tailscale", X_OK) ==
        0) {
      CommandResult result =
          commands_.Run({kAndroidBinaryDirectory + "chroot", "/data/ubuntu",
                         "/opt/field-tailscale/current/tailscale",
                         "--socket=/run/field-tailscale/tailscaled.sock",
                         "status", "--json", "--peers=false"},
                        3500);
      size_t key = result.output.find("\"BackendState\"");
      tailnet_state_ = "unavailable";
      if (result.code == 0 && key != std::string::npos) {
        size_t colon = result.output.find(':', key);
        size_t begin = result.output.find('"', colon);
        size_t end = result.output.find('"', begin + 1);
        if (begin != std::string::npos && end != std::string::npos &&
            end - begin < 64) {
          tailnet_state_ = result.output.substr(begin + 1, end - begin - 1);
        }
      }
    }
  }
  observation.internet_validation = internet_validation_;
  observation.tailnet_state = tailnet_state_;
  observation.carrier =
      storage_
          .ReadFile("/sys/class/net/" + config.ethernet_interface + "/carrier")
          .rfind("1", 0) == 0;
  std::string backup =
      config.fallback_cidr.substr(0, config.fallback_cidr.find('/'));
  observation.ethernet_address =
      FirstAddress(config.ethernet_interface, backup);
  observation.dhcp =
      observation.carrier && !observation.ethernet_address.empty();
  if (observation.ethernet_address.empty()) {
    observation.ethernet_address = FirstAddress(config.ethernet_interface);
  }
  observation.fallback = observation.ethernet_address == backup;

  CommandResult wifi_status = RunWifiCommand(commands_, {"status"});
  CommandResult wireless_interfaces =
      commands_.Run({kAndroidBinaryDirectory + "iw", "dev"});
  if (!CommandSucceeded(wifi_status) ||
      !CommandSucceeded(wireless_interfaces) || wifi_status.output.empty()) {
    return observation;
  }
  // Only control the configured radio. An unrelated Wi-Fi AP must not be
  // touched.
  std::istringstream lines(wireless_interfaces.output);
  std::string line;
  std::string interface;
  bool radio_seen = false;
  while (std::getline(lines, line)) {
    std::vector<std::string> words = SplitWords(line);
    if (words.size() < 2) continue;
    if (words[0] == "Interface") {
      interface = words[1];
      if (interface == config.wifi_interface) radio_seen = true;
    }
    if (interface == config.wifi_interface && words[0] == "type" &&
        words[1] == "AP") {
      observation.hotspot_active = true;
      observation.hotspot_interface = interface;
    }
  }
  observation.ready =
      radio_seen ||
      wifi_status.output.find("Wifi is disabled") != std::string::npos;
  if (observation.hotspot_active) {
    observation.hotspot_address = FirstAddress(observation.hotspot_interface);
    CommandResult saved = RunWifiCommand(commands_, {"list-networks"});
    std::istringstream network_list(saved.output);
    while (CommandSucceeded(saved) && std::getline(network_list, line)) {
      std::vector<std::string> words = SplitWords(line);
      if (words.size() >= 2 &&
          words[0].find_first_not_of("0123456789") == std::string::npos) {
        observation.saved_wifi_candidate = true;
      }
    }
  } else if (radio_seen) {
    CommandResult link = commands_.Run(
        {kAndroidBinaryDirectory + "iw", "dev", config.wifi_interface, "link"});
    std::istringstream information(link.output);
    while (std::getline(information, line)) {
      std::vector<std::string> words = SplitWords(line);
      if (words.size() >= 2 && words[0] == "freq:") {
        observation.frequency_mhz = atoi(words[1].c_str());
      }
    }
    observation.wifi_address = FirstAddress(config.wifi_interface);
    CommandResult routes = ReadRoutes(commands_);
    observation.wifi_healthy = observation.frequency_mhz >= 2400 &&
                               observation.frequency_mhz <= 2500 &&
                               !observation.wifi_address.empty() &&
                               CommandSucceeded(routes) &&
                               DefaultRouteOn(routes, config.wifi_interface);
  }
  return observation;
}
