#include "lease_data.hpp"

#include <charconv>
#include <sstream>

bool LeaseIpv4(const std::string& value, uint32_t& address) {
  size_t position = 0;
  address = 0;
  for (int octet = 0; octet < 4; ++octet) {
    size_t end = octet == 3 ? value.size() : value.find('.', position);
    if (end == std::string::npos || end == position || end - position > 3 ||
        (end - position > 1 && value[position] == '0')) {
      return false;
    }
    unsigned part = 0;
    auto parsed =
        std::from_chars(value.data() + position, value.data() + end, part);
    if (parsed.ec != std::errc{} || parsed.ptr != value.data() + end ||
        part > 255) {
      return false;
    }
    address = (address << 8) | part;
    position = end + 1;
  }
  return true;
}

bool LeaseUnicast(const std::string& value) {
  uint32_t address = 0;
  return LeaseIpv4(value, address) && address != 0 && address >> 24 &&
         address >> 24 != 127 && address >> 28 < 14;
}

bool Lease::Read(const std::string& wire) {
  std::istringstream input(wire);
  return std::getline(input, interface) && std::getline(input, cidr) &&
         std::getline(input, router) && std::getline(input, dns);
}

std::string Lease::Serialize() const {
  return interface + "\n" + cidr + "\n" + router + "\n" + dns + "\n";
}
