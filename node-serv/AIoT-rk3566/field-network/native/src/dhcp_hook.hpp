#pragma once

#include <optional>
#include <string>

/** @brief udhcpc 事件环境中提供的租约字段。 */
struct DhcpHookInput {
  std::string interface;
  std::string ip;
  std::string subnet;
  std::string router;
  std::string dns;
};

/** @brief hook 处理结果；offer 有值时应发布对应租约记录。 */
struct DhcpHookResult {
  int code;
  std::optional<std::string> offer;
};

/** @brief 验证 DHCP 事件及字段，生成可选的租约记录。 */
DhcpHookResult HandleDhcpHook(const std::string& event,
                              const DhcpHookInput& input);
/** @brief 板端 hook 入口：读取环境变量并按需写入租约记录。 */
int RunDhcpHook(const std::string& event);
