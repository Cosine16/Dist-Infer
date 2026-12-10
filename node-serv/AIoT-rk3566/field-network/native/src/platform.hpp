#pragma once

#include <string>
#include <vector>

#include "lease.hpp"
#include "runtime.hpp"
#include "ssh_supervisor.hpp"
#include "wireless_recovery.hpp"

/** @brief 返回指定接口当前的 IPv4 地址。 */
std::vector<std::string> InterfaceIpv4Addresses(const std::string& interface);

/** @brief 通过板端进程、网络状态和 Android init 实现 SSH 操作。 */
class AndroidSshOperations final : public SshOperations {
 public:
  AndroidSshOperations(CommandRunner& commands, StateStorage& storage)
      : commands_(commands), storage_(storage) {}

  SshObservation Observe() override;
  bool SessionsIdle() override;
  CommandResult ReadInitServiceState() override;
  CommandResult RequestInitServiceStart() override;

 private:
  CommandRunner& commands_;
  StateStorage& storage_;
};

/** @brief 将有线恢复操作连接到板端命令、存储和 DHCP 子进程。 */
class AndroidWiredEffects final : public WiredLeaseEffects {
 public:
  AndroidWiredEffects(CommandRunner& commands, StateStorage& storage,
                      Clock& clock, SshOperations& ssh)
      : commands_(commands), storage_(storage), clock_(clock), ssh_(ssh) {}

  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned timeout_ms = 3000) override;
  std::string ReadFile(const std::string& path) override;
  bool WriteAtomically(const std::string& path,
                       const std::string& contents) override;
  void RemoveFile(const std::string& path) override;
  int64_t SecondsNow() override;
  bool SessionsIdle() override;
  std::string HookExecutable() override;
  bool HasDhcpClient() override;
  bool LaunchDhcp(const std::string& interface,
                  const std::string& executable) override;
  bool DhcpClientExited() override;
  bool StopDhcpClient() override;
  bool UpdateDns(const std::string& nameservers) override;
  bool EthernetInterfaceExists(const std::string& interface) override;
  std::vector<std::string> InterfaceAddresses(
      const std::string& interface) override;

 private:
  CommandRunner& commands_;
  StateStorage& storage_;
  Clock& clock_;
  SshOperations& ssh_;
  ChildProcess dhcp_client_;
};

/** @brief 将无线恢复操作连接到板端环境和热点 DHCP 子进程。 */
class AndroidWirelessOperations final : public WirelessOperations {
 public:
  AndroidWirelessOperations(CommandRunner& commands, StateStorage& storage,
                            SshOperations& ssh)
      : commands_(commands), storage_(storage), ssh_(ssh) {}

  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned timeout_ms = 3000) override;
  std::string ReadFile(const std::string& path, size_t limit = 8192) override;
  std::vector<std::string> InterfaceAddresses(
      const std::string& interface) override;
  std::string ReadHotspotCredential() override;
  bool SessionsIdle() override;
  bool Ipv6Available() override;
  bool HotspotDhcpRunning(const std::string& network) override;
  bool StartHotspotDhcp(const std::vector<std::string>& arguments,
                        const std::string& network) override;
  bool StopHotspotDhcp() override;

 private:
  CommandRunner& commands_;
  StateStorage& storage_;
  SshOperations& ssh_;
  ChildProcess hotspot_dhcp_;
  std::string hotspot_dhcp_network_;
};

/** @brief 采集网卡、路由、Wi-Fi 和连通性，构造恢复流程所用快照。 */
class NetworkObserver {
 public:
  NetworkObserver(CommandRunner& commands, StateStorage& storage, Clock& clock)
      : commands_(commands), storage_(storage), clock_(clock) {}

  Observation Observe(const Config& config, const SshObservation& ssh);

 private:
  CommandRunner& commands_;
  StateStorage& storage_;
  Clock& clock_;
  int64_t health_seconds_ = -60;
  std::string tailnet_state_ = "unknown";
  std::string internet_validation_ = "unknown";
};
