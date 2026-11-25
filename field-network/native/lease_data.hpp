#pragma once

#include <cstdint>
#include <string>

bool leaseIpv4(const std::string& value, uint32_t& address);
bool leaseUnicast(const std::string& value);

struct Lease {
    std::string iface, cidr, router, dns;
    bool read(const std::string& wire);
    std::string serialize() const;
};
