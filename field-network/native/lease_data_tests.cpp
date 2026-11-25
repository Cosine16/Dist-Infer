#include "lease_data.hpp"

#include <cstdio>
#include <cstdlib>

#define CHECK(expr) do { if (!(expr)) { \
    std::fprintf(stderr, "line %d: %s\n", __LINE__, #expr); \
    std::exit(1); \
} } while (false)

int main() {
    const std::string wire = "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8\n";
    Lease lease;
    CHECK(lease.read(wire));
    CHECK(lease.iface == "eth0");
    CHECK(lease.cidr == "192.168.137.10/24");
    CHECK(lease.router == "192.168.137.1");
    CHECK(lease.dns == "1.1.1.1 8.8.8.8");
    CHECK(lease.serialize() == wire);

    Lease cleared;
    CHECK(cleared.read("wlan0\n\n\n\n"));
    CHECK(cleared.iface == "wlan0");
    CHECK(cleared.cidr.empty());
    CHECK(cleared.router.empty());
    CHECK(cleared.dns.empty());
    CHECK(cleared.serialize() == "wlan0\n\n\n\n");

    Lease truncated;
    CHECK(!truncated.read("eth0\n192.168.137.10/24\n192.168.137.1"));
    CHECK(!truncated.read(""));
}
