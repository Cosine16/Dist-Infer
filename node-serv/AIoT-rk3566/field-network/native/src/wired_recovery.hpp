#pragma once

#include <cstdint>
#include <string>

#include "lease.hpp"

/** @brief 协调有线接口启用、DHCP 租约以及备用地址恢复。 */
class WiredRecovery {
 public:
  explicit WiredRecovery(WiredLeaseEffects& effects) : effects_(effects) {}

  /** @brief 执行一轮有线恢复；返回非空诊断或空字符串。 */
  std::string Recover(const Config& config, const Observation& sample,
                      int64_t now);
  /** @brief 停止并清理本服务管理的 DHCP 租约。 */
  bool Release(const Config& config);
  /** @brief 尝试删除配置中的有线备用地址。 */
  bool RemoveFallback(const Config& config);
  /** @brief 配置切换后重置有线初始化和策略状态。 */
  void ResetForConfiguration();

 private:
  std::string StartEthernet(const Config& config);
  std::string AssignFallback(const Config& config);

  WiredLeaseEffects& effects_;
  WiredLease lease_;
  Policy wired_policy_;
  bool ethernet_initialized_ = false;
  int64_t last_initialization_seconds_ = -10;
  int64_t last_fallback_seconds_ = -30;
};
