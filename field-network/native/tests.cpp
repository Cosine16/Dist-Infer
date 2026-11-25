#include <cstdio>
#include <cstdlib>

#include "policy.hpp"

#define CHECK(expression)                                           \
  do {                                                              \
    if (!(expression)) {                                            \
      std::fprintf(stderr, "line %d: %s\n", __LINE__, #expression); \
      std::exit(1);                                                 \
    }                                                               \
  } while (false)

int main() {
  Config config;
  std::string json =
      R"({"version":1,"revision":12,"ethernetInterface":"eth0","wifiInterface":"wlan0","fallbackCidr":"192.168.137.203/24","hotspotCidr":"192.168.86.1/24","hotspotSsid":"RK3566-Field","dhcpWaitSeconds":45,"hotspotIdleSeconds":300,"staRetrySeconds":30,"linkFailureSeconds":30})";
  CHECK(ParseConfig(json, config));
  CHECK(config.revision == 12);
  std::string invalid = json;
  invalid.replace(invalid.find("192.168.86.1"), 12, "192.168.137.1");
  CHECK(!ParseConfig(invalid, config));
  CHECK(!ParseConfig(json + "x", config));
  CHECK(!ParseConfig(json.substr(0, json.size() - 1) + ",\"version\":1}",
                     config));

  Sample sample;
  sample.ready = true;
  sample.sessions = Sessions::kIdle;
  Policy policy;
  CHECK(policy.Step(0, config, sample).wireless == Action::kNone);
  CHECK(policy.Step(44, config, sample).wireless == Action::kNone);
  sample.sessions = Sessions::kActive;
  CHECK(policy.Step(45, config, sample).wireless == Action::kNone);
  sample.sessions = Sessions::kUnknown;
  CHECK(policy.Step(46, config, sample).wireless == Action::kNone);
  sample.sessions = Sessions::kIdle;
  CHECK(policy.Step(47, config, sample).wireless == Action::kStartHotspot);
  sample.hotspot_active = true;
  policy.Step(48, config, sample);
  CHECK(policy.Step(348, config, sample).wireless == Action::kNone);
  sample.saved_wifi_candidate = true;
  sample.sessions = Sessions::kActive;
  policy.Step(349, config, sample);
  sample.sessions = Sessions::kIdle;
  policy.Step(350, config, sample);
  CHECK(policy.Step(649, config, sample).wireless == Action::kNone);
  CHECK(policy.Step(650, config, sample).wireless == Action::kTryStation);
  policy.RetryStarted(650);
  sample.hotspot_active = false;
  CHECK(policy.Step(679, config, sample).wireless == Action::kNone);
  CHECK(policy.Step(680, config, sample).wireless == Action::kStartHotspot);
  sample.wifi_healthy = true;
  CHECK(policy.Step(681, config, sample).wireless == Action::kNone);
  CHECK(policy.GetMode() == Mode::kHealthy);
  CHECK(policy.Step(10000, config, sample).wireless == Action::kNone);
  sample.wifi_healthy = false;
  policy.Step(10001, config, sample);
  CHECK(policy.Step(10030, config, sample).wireless == Action::kNone);
  CHECK(policy.GetMode() == Mode::kHealthy);
  policy.Step(10031, config, sample);
  CHECK(policy.GetMode() == Mode::kWaiting);
  CHECK(policy.Step(10075, config, sample).wireless == Action::kNone);
  CHECK(policy.Step(10076, config, sample).wireless == Action::kStartHotspot);

  Policy wired;
  sample.carrier = true;
  wired.Step(0, config, sample);
  Decision decision = wired.Step(45, config, sample);
  CHECK(decision.assign_fallback && decision.wireless == Action::kStartHotspot);
  sample.fallback = true;
  CHECK(!wired.Step(46, config, sample).assign_fallback);
  sample.dhcp = true;
  CHECK(wired.Step(47, config, sample).wireless == Action::kNone);
  sample.carrier = false;
  sample.dhcp = false;
  sample.fallback = false;
  CHECK(wired.Step(48, config, sample).wireless == Action::kNone);
  CHECK(wired.Step(92, config, sample).wireless == Action::kNone);
  CHECK(wired.Step(93, config, sample).wireless == Action::kStartHotspot);
}
