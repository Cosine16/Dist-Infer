#include "dhcp_hook.hpp"

#include <cstdio>
#include <cstdlib>

#define CHECK(expr) do { if (!(expr)) { \
    std::fprintf(stderr, "line %d: %s\n", __LINE__, #expr); \
    std::exit(1); \
} } while (false)

DhcpHookInput validInput() {
    DhcpHookInput input;
    input.iface = "eth0";
    input.ip = "192.168.137.10";
    input.subnet = "255.255.255.0";
    input.router = "192.168.137.1 192.168.137.254";
    input.dns = "1.1.1.1 8.8.8.8 9.9.9.9";
    return input;
}

void expectRejected(const DhcpHookInput& input) {
    auto result = handleDhcpHook("bound", input);
    CHECK(result.code == 1);
    CHECK(!result.offer.has_value());
}

int main() {
    auto input = validInput();
    // Preserve the existing limit: inspect at most three DNS tokens, not three valid servers.
    input.dns = "invalid 1.1.1.1 8.8.8.8 9.9.9.9";
    auto bound = handleDhcpHook("bound", input);
    CHECK(bound.code == 0);
    CHECK(bound.offer.has_value());
    CHECK(*bound.offer == "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8\n");

    auto renew = handleDhcpHook("renew", validInput());
    CHECK(renew.code == 0);
    CHECK(renew.offer.has_value());
    CHECK(*renew.offer == "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8 9.9.9.9\n");

    for (const char* event : {"deconfig", "nak"}) {
        auto cleared = handleDhcpHook(event, validInput());
        CHECK(cleared.code == 0);
        CHECK(cleared.offer.has_value());
        CHECK(*cleared.offer == "eth0\n\n\n\n");
    }

    auto ignored = handleDhcpHook("stopped", validInput());
    CHECK(ignored.code == 0);
    CHECK(!ignored.offer.has_value());

    input = validInput();
    input.router.clear();
    input.dns = "127.0.0.1 224.0.0.1 0.0.0.0";
    auto optional = handleDhcpHook("bound", input);
    CHECK(optional.code == 0);
    CHECK(optional.offer.has_value());
    CHECK(*optional.offer == "eth0\n192.168.137.10/24\n\n\n");

    input = validInput();
    input.router = "192.168.138.1";
    auto otherSubnet = handleDhcpHook("bound", input);
    CHECK(otherSubnet.code == 0);
    CHECK(otherSubnet.offer.has_value());
    CHECK(*otherSubnet.offer == "eth0\n192.168.137.10/24\n\n1.1.1.1 8.8.8.8 9.9.9.9\n");

    input = validInput();
    input.ip = "127.0.0.1";
    expectRejected(input);
    input = validInput();
    input.ip = "192.168.137.999";
    expectRejected(input);
    input = validInput();
    input.subnet = "255.0.255.0";
    expectRejected(input);
    input = validInput();
    input.subnet = "0.0.0.0";
    expectRejected(input);
}
