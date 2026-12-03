#pragma once

#include <string>

#include "policy.hpp"

/** @brief 板端配置、状态和服务自有运行文件所在目录。 */
inline constexpr char kStateDirectory[] = "/data/vendor/field-network/";

/** @brief 策略采样及状态报告所需的地址、SSH 和连通性信息。 */
struct Observation : Sample {
  std::string ethernet_address;
  std::string wifi_address;
  std::string hotspot_address;
  std::string hotspot_interface;
  std::string session_addresses;
  std::string tailnet_state;
  std::string internet_validation;
  int frequency_mhz = 0;
  bool ssh_listening = false;
};
