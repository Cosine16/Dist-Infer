#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "policy.hpp"
#include "process.hpp"

/** @brief 将整数 IPv4 地址格式化为点分十进制。 */
std::string Ipv4String(uint32_t address);
std::vector<std::string> SplitWords(const std::string& text);
bool CommandSucceeded(const CommandResult& result);
bool DefaultRouteOn(const CommandResult& routes, const std::string& interface);
/** @brief 检查候选网段是否与路由冲突；可忽略指定接口的路由。 */
bool SubnetAvailable(const Prefix& candidate, const CommandResult& routes,
                     const std::string& ignored_interface = "");
