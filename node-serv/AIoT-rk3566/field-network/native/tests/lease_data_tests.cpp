#include <cstdio>
#include <cstdlib>

#include "lease_data.hpp"

#define CHECK(expression)                                           \
  do {                                                              \
    if (!(expression)) {                                            \
      std::fprintf(stderr, "line %d: %s\n", __LINE__, #expression); \
      std::exit(1);                                                 \
    }                                                               \
  } while (false)

int main() {
  const std::string wire =
      "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8\n";
  Lease lease;
  CHECK(lease.Read(wire));
  CHECK(lease.interface == "eth0");
  CHECK(lease.cidr == "192.168.137.10/24");
  CHECK(lease.router == "192.168.137.1");
  CHECK(lease.dns == "1.1.1.1 8.8.8.8");
  CHECK(lease.Serialize() == wire);

  Lease cleared;
  CHECK(cleared.Read("wlan0\n\n\n\n"));
  CHECK(cleared.interface == "wlan0");
  CHECK(cleared.cidr.empty());
  CHECK(cleared.router.empty());
  CHECK(cleared.dns.empty());
  CHECK(cleared.Serialize() == "wlan0\n\n\n\n");

  Lease truncated;
  CHECK(!truncated.Read("eth0\n192.168.137.10/24\n192.168.137.1"));
  CHECK(!truncated.Read(""));
}
