#include "dhcp_hook.hpp"

#include "lease_data.hpp"

#include <sstream>

namespace {
std::string first(const std::string& line) {
    std::istringstream in(line);
    std::string value;
    in >> value;
    return value;
}
}

DhcpHookResult handleDhcpHook(const std::string& event, const DhcpHookInput& input) {
    if (event == "deconfig" || event == "nak")
        return {0, Lease{input.iface, {}, {}, {}}.serialize()};
    if (event != "renew" && event != "bound") return {0, std::nullopt};

    uint32_t address = 0, mask = 0;
    if (!leaseUnicast(input.ip) || !leaseIpv4(input.ip, address) ||
        !leaseIpv4(input.subnet, mask) || !mask || ((~mask + 1) & ~mask) != 0)
        return {1, std::nullopt};
    auto cidr = input.ip + "/" + std::to_string(__builtin_popcount(mask));

    auto router = first(input.router);
    uint32_t gateway = 0;
    if (!leaseUnicast(router) || !leaseIpv4(router, gateway) || ((gateway ^ address) & mask))
        router.clear();

    std::istringstream servers(input.dns);
    std::string entry, validated;
    for (int i = 0; i < 3 && servers >> entry; ++i) {
        if (leaseUnicast(entry)) validated += (validated.empty() ? "" : " ") + entry;
    }
    return {0, Lease{input.iface, cidr, router, validated}.serialize()};
}
