#pragma once

#include <optional>
#include <string>

struct DhcpHookInput {
    std::string iface, ip, subnet, router, dns;
};

struct DhcpHookResult {
    int code;
    std::optional<std::string> offer;
};

DhcpHookResult handleDhcpHook(const std::string& event, const DhcpHookInput& input);
