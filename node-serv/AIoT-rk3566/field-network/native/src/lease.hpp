#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "observation.hpp"
#include "process.hpp"

/**
 * @brief 有线恢复流程所需的系统操作。
 * @details 覆盖命令、文件、DHCP 子进程、DNS 和接口查询；生产环境由
 *          AndroidWiredEffects 实现，测试可注入替身。
 */
class WiredLeaseEffects {
 public:
  virtual ~WiredLeaseEffects() = default;
  virtual CommandResult Run(const std::vector<std::string>& arguments,
                            unsigned timeout_ms = 3000) = 0;
  virtual std::string ReadFile(const std::string& path) = 0;
  virtual bool WriteAtomically(const std::string& path,
                               const std::string& contents) = 0;
  virtual void RemoveFile(const std::string& path) = 0;
  virtual int64_t SecondsNow() = 0;
  /**
   * @brief Reobserves SSH beside each operation that could interrupt a session.
   * @return True only for confirmed idle; active, unknown, and read failures defer work.
   * @see Sessions for the shared fail-closed contract and regression evidence.
   */
  virtual bool SessionsIdle() = 0;
  /** @brief 返回作为 DHCP hook 使用的可执行文件路径。 */
  virtual std::string HookExecutable() = 0;
  /** @brief 查询本适配器是否持有 DHCP 子进程。 */
  virtual bool HasDhcpClient() = 0;
  /** @brief 在指定接口启动 DHCP 客户端，并使用 executable 处理事件。 */
  virtual bool LaunchDhcp(const std::string& interface,
                          const std::string& executable) = 0;
  /** @brief 轮询托管的 DHCP 子进程是否已经退出。 */
  virtual bool DhcpClientExited() = 0;
  /** @brief 停止本适配器持有的 DHCP 子进程。 */
  virtual bool StopDhcpClient() = 0;
  /** @brief 应用 DHCP 返回的 DNS 服务器列表。 */
  virtual bool UpdateDns(const std::string& nameservers) = 0;
  virtual bool EthernetInterfaceExists(const std::string& interface) = 0;
  virtual std::vector<std::string> InterfaceAddresses(
      const std::string& interface) = 0;
};

/**
 * @brief Manages the daemon-owned DHCP child and its wired lease resources.
 * @details An equal address or route is not proof of ownership. Only resources
 *          actually added by this service, or retained in its owned record after a
 *          partial failure, are eligible for later cleanup; external state is kept.
 */
class WiredLease {
 public:
  /**
   * @brief 根据采样推进 DHCP 请求、租约应用或清理。
   * @return 非空时为本轮诊断信息，空字符串表示没有新的诊断。
   */
  std::string Tick(const Config& config, const Observation& sample,
                   WiredLeaseEffects& effects);
  /** @brief 在允许操作时停止托管客户端并清理托管租约。 */
  bool Release(const Config& config, WiredLeaseEffects& effects);

 private:
  bool Clean(const Config& config, WiredLeaseEffects& effects);

  int64_t last_start_seconds_ = -30;
};
