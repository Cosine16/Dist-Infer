#include "lease_data.hpp"

#include <charconv>
#include <sstream>

bool leaseIpv4(const std::string& value, uint32_t& address) {
    size_t pos = 0;
    address = 0;
    for (int octet = 0; octet < 4; ++octet) {
        size_t end = octet == 3 ? value.size() : value.find('.', pos);
        if (end == std::string::npos || end == pos || end - pos > 3 ||
            (end - pos > 1 && value[pos] == '0')) return false;
        unsigned part = 0;
        auto parsed = std::from_chars(value.data() + pos, value.data() + end, part);
        if (parsed.ec != std::errc{} || parsed.ptr != value.data() + end || part > 255)
            return false;
        address = (address << 8) | part;
        pos = end + 1;
    }
    return true;
}

bool leaseUnicast(const std::string& value) {
    uint32_t address = 0;
    return leaseIpv4(value, address) && address != 0 && address >> 24 &&
        address >> 24 != 127 && address >> 28 < 14;
}

bool Lease::read(const std::string& wire) {
    std::istringstream in(wire);
    return std::getline(in, iface) && std::getline(in, cidr) &&
        std::getline(in, router) && std::getline(in, dns);
}

std::string Lease::serialize() const {
    return iface + "\n" + cidr + "\n" + router + "\n" + dns + "\n";
}
