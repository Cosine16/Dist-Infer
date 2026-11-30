#pragma once

#include <cstdint>
#include <string>

bool LeaseIpv4(const std::string& value, uint32_t& address);
bool LeaseUnicast(const std::string& value);

struct Lease {
  std::string interface;
  std::string cidr;
  std::string router;
  std::string dns;

  bool Read(const std::string& wire);
  std::string Serialize() const;
};
