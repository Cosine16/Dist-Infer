#include <cstdio>
#include <cstdlib>

#include "dhcp_hook.hpp"

#define CHECK(expression)                                           \
  do {                                                              \
    if (!(expression)) {                                            \
      std::fprintf(stderr, "line %d: %s\n", __LINE__, #expression); \
      std::exit(1);                                                 \
    }                                                               \
  } while (false)

namespace {
DhcpHookInput ValidInput() {
  DhcpHookInput input;
  input.interface = "eth0";
  input.ip = "192.168.137.10";
  input.subnet = "255.255.255.0";
  input.router = "192.168.137.1 192.168.137.254";
  input.dns = "1.1.1.1 8.8.8.8 9.9.9.9";
  return input;
}

void ExpectRejected(const DhcpHookInput& input) {
  DhcpHookResult result = HandleDhcpHook("bound", input);
  CHECK(result.code == 1);
  CHECK(!result.offer.has_value());
}
}  // namespace

int main() {
  DhcpHookInput input = ValidInput();
  // Inspect at most three DNS tokens, not three valid servers.
  input.dns = "invalid 1.1.1.1 8.8.8.8 9.9.9.9";
  DhcpHookResult bound = HandleDhcpHook("bound", input);
  CHECK(bound.code == 0);
  CHECK(bound.offer.has_value());
  CHECK(*bound.offer ==
        "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8\n");

  DhcpHookResult renew = HandleDhcpHook("renew", ValidInput());
  CHECK(renew.code == 0);
  CHECK(renew.offer.has_value());
  CHECK(*renew.offer ==
        "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8 9.9.9.9\n");

  for (const char* event : {"deconfig", "nak"}) {
    DhcpHookResult cleared = HandleDhcpHook(event, ValidInput());
    CHECK(cleared.code == 0);
    CHECK(cleared.offer.has_value());
    CHECK(*cleared.offer == "eth0\n\n\n\n");
  }

  DhcpHookResult ignored = HandleDhcpHook("stopped", ValidInput());
  CHECK(ignored.code == 0);
  CHECK(!ignored.offer.has_value());

  input = ValidInput();
  input.router.clear();
  input.dns = "127.0.0.1 224.0.0.1 0.0.0.0";
  DhcpHookResult optional = HandleDhcpHook("bound", input);
  CHECK(optional.code == 0);
  CHECK(optional.offer.has_value());
  CHECK(*optional.offer == "eth0\n192.168.137.10/24\n\n\n");

  input = ValidInput();
  input.router = "192.168.138.1";
  DhcpHookResult other_subnet = HandleDhcpHook("bound", input);
  CHECK(other_subnet.code == 0);
  CHECK(other_subnet.offer.has_value());
  CHECK(*other_subnet.offer ==
        "eth0\n192.168.137.10/24\n\n1.1.1.1 8.8.8.8 9.9.9.9\n");

  input = ValidInput();
  input.ip = "127.0.0.1";
  ExpectRejected(input);
  input = ValidInput();
  input.ip = "192.168.137.999";
  ExpectRejected(input);
  input = ValidInput();
  input.subnet = "255.0.255.0";
  ExpectRejected(input);
  input = ValidInput();
  input.subnet = "0.0.0.0";
  ExpectRejected(input);
}
