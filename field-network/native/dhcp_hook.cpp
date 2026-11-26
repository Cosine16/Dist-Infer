#include "dhcp_hook.hpp"

#include <sstream>

#include "lease_data.hpp"

namespace {
std::string FirstWord(const std::string& line) {
  std::istringstream input(line);
  std::string value;
  input >> value;
  return value;
}
}  // namespace

DhcpHookResult HandleDhcpHook(const std::string& event,
                              const DhcpHookInput& input) {
  if (event == "deconfig" || event == "nak") {
    return {0, Lease{input.interface, {}, {}, {}}.Serialize()};
  }
  if (event != "renew" && event != "bound") return {0, std::nullopt};

  uint32_t address = 0;
  uint32_t mask = 0;
  if (!LeaseUnicast(input.ip) || !LeaseIpv4(input.ip, address) ||
      !LeaseIpv4(input.subnet, mask) || !mask || ((~mask + 1) & ~mask) != 0) {
    return {1, std::nullopt};
  }
  std::string cidr = input.ip + "/" + std::to_string(__builtin_popcount(mask));

  std::string router = FirstWord(input.router);
  uint32_t gateway = 0;
  if (!LeaseUnicast(router) || !LeaseIpv4(router, gateway) ||
      ((gateway ^ address) & mask)) {
    router.clear();
  }

  std::istringstream servers(input.dns);
  std::string entry;
  std::string validated;
  for (int index = 0; index < 3 && servers >> entry; ++index) {
    if (LeaseUnicast(entry))
      validated += (validated.empty() ? "" : " ") + entry;
  }
  return {0, Lease{input.interface, cidr, router, validated}.Serialize()};
}
