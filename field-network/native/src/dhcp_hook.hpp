#pragma once

#include <optional>
#include <string>

struct DhcpHookInput {
  std::string interface;
  std::string ip;
  std::string subnet;
  std::string router;
  std::string dns;
};

struct DhcpHookResult {
  int code;
  std::optional<std::string> offer;
};

DhcpHookResult HandleDhcpHook(const std::string& event,
                              const DhcpHookInput& input);
int RunDhcpHook(const std::string& event);
