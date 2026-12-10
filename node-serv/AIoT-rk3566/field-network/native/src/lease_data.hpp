#pragma once

#include <cstdint>
#include <string>

bool LeaseIpv4(const std::string& value, uint32_t& address);
bool LeaseUnicast(const std::string& value);

/** @brief DHCP 租约中供服务使用的接口、地址、路由和 DNS。 */
struct Lease {
  std::string interface;
  std::string cidr;
  std::string router;
  std::string dns;

  /** @brief 从服务内部序列化格式读取租约；无效输入返回 false。 */
  bool Read(const std::string& wire);
  /** @brief 序列化为服务内部租约记录格式。 */
  std::string Serialize() const;
};
