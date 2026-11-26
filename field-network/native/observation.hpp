#pragma once

#include <string>

#include "policy.hpp"

inline constexpr char kStateDirectory[] = "/data/vendor/field-network/";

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
