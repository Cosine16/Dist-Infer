#include <fcntl.h>
#include <net/if.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <unistd.h>

#include <climits>
#include <csignal>
#include <cstdlib>
#include <sstream>

#include "dhcp_hook.hpp"
#include "lease_data.hpp"
#include "platform.hpp"
#include "resources.hpp"

namespace {
const std::string kOfferPath = std::string(kStateDirectory) + "wired.offer";

std::string Environment(const char* name) {
  const char* value = getenv(name);
  return value ? value : "";
}

int WriteDnsInsideChroot(const std::string& nameservers) {
  if (chroot("/data/ubuntu") < 0 || chdir("/") < 0) return 1;
  char target[PATH_MAX];
  if (!realpath("/etc/resolv.conf", target)) return 1;
  std::string text;
  std::istringstream input(nameservers);
  std::string address;
  while (input >> address) {
    if (!LeaseUnicast(address)) return 1;
    text += "nameserver " + address + "\n";
  }
  PosixStateStorage storage;
  if (storage.ReadFile(target) == text) return 0;
  struct stat metadata {};
  if (stat(target, &metadata) < 0 || !S_ISREG(metadata.st_mode)) return 1;
  // Replace the resolved regular-file target inside the chroot, not its
  // symlink.
  TemporaryFile temporary = TemporaryFile::Create(
      std::string(target) + ".field-network.tmp", metadata.st_mode & 0777,
      TemporaryFileMode::kExclusive);
  if (!temporary.IsValid() || !temporary.WriteAndSync(text)) return 1;
  return temporary.Commit(target) ? 0 : 1;
}

bool WriteDns(const std::string& nameservers) {
  if (nameservers.empty()) return true;
  pid_t pid = fork();
  if (pid == 0) _exit(WriteDnsInsideChroot(nameservers));
  if (pid < 0) return false;
  ChildProcess child(pid);
  return child.Wait() && child.ExitCode() == 0;
}
}  // namespace

CommandResult AndroidWiredEffects::Run(
    const std::vector<std::string>& arguments, unsigned timeout_ms) {
  return commands_.Run(arguments, timeout_ms);
}

std::string AndroidWiredEffects::ReadFile(const std::string& path) {
  return storage_.ReadFile(path);
}

bool AndroidWiredEffects::WriteAtomically(const std::string& path,
                                          const std::string& contents) {
  return storage_.WriteAtomically(path, contents);
}

void AndroidWiredEffects::RemoveFile(const std::string& path) {
  storage_.RemoveFile(path);
}

int64_t AndroidWiredEffects::SecondsNow() { return clock_.SecondsNow(); }

bool AndroidWiredEffects::SessionsIdle() { return ssh_.SessionsIdle(); }

std::string AndroidWiredEffects::HookExecutable() {
  char executable[PATH_MAX];
  ssize_t count =
      readlink("/proc/self/exe", executable, sizeof(executable) - 1);
  return count > 0 ? std::string(executable, count) : std::string{};
}

bool AndroidWiredEffects::HasDhcpClient() { return dhcp_client_.IsOwned(); }

bool AndroidWiredEffects::LaunchDhcp(const std::string& interface,
                                     const std::string& executable) {
  std::vector<std::string> arguments{"busybox", "udhcpc", "-f",      "-t", "2",
                                     "-T",      "2",      "-A",      "15", "-i",
                                     interface, "-s",     executable};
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
    setenv("FIELD_NETWORK_DHCP", "1", 1);
    execv("/system/bin/busybox", argv.data());
    _exit(127);
  }
  if (child < 0) return false;
  return dhcp_client_.ReplaceWith(ChildProcess(child));
}

bool AndroidWiredEffects::DhcpClientExited() {
  return dhcp_client_.Poll() == ChildState::kExited;
}

bool AndroidWiredEffects::StopDhcpClient() { return dhcp_client_.Stop(); }

bool AndroidWiredEffects::UpdateDns(const std::string& nameservers) {
  return WriteDns(nameservers);
}

bool AndroidWiredEffects::EthernetInterfaceExists(
    const std::string& interface) {
  return if_nametoindex(interface.c_str()) != 0;
}

std::vector<std::string> AndroidWiredEffects::InterfaceAddresses(
    const std::string& interface) {
  return InterfaceIpv4Addresses(interface);
}

// udhcpc 回调复用本可执行文件；只接受本服务启动的受控 hook 环境。
int RunDhcpHook(const std::string& event) {
  if (geteuid() != 0 || Environment("FIELD_NETWORK_DHCP") != "1") return 1;
  DhcpHookInput input{Environment("interface"), Environment("ip"),
                      Environment("subnet"), Environment("router"),
                      Environment("dns")};
  DhcpHookResult result = HandleDhcpHook(event, input);
  if (!result.offer) return result.code;
  PosixStateStorage storage;
  return storage.WriteAtomically(kOfferPath, *result.offer) ? 0 : 1;
}
