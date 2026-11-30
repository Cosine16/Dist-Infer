#pragma once

#include <cstdint>
#include <string>

struct Config {
  int revision = 1;
  int dhcp_wait_seconds = 45;
  int hotspot_idle_seconds = 300;
  int sta_retry_seconds = 30;
  int link_failure_seconds = 30;
  std::string ethernet_interface = "eth0";
  std::string wifi_interface = "wlan0";
  std::string fallback_cidr = "192.168.137.203/24";
  std::string hotspot_cidr = "192.168.86.1/24";
  std::string hotspot_ssid = "RK3566-Field";
};

bool ParseConfig(const std::string& json, Config& config);

struct Prefix {
  uint32_t ip = 0;
  uint32_t mask = 0;
  unsigned bits = 0;

  bool Overlaps(Prefix other) const {
    return ((ip ^ other.ip) & mask & other.mask) == 0;
  }
};

bool ParsePrefix(const std::string& text, Prefix& prefix);
bool ParseHostPrefix(const std::string& text, Prefix& prefix);

enum class Sessions { kUnknown, kActive, kIdle };
enum class Mode { kWaiting, kHotspot, kRetrying, kHealthy };
enum class Action { kNone, kStartHotspot, kTryStation };

struct Sample {
  bool ready = false;
  bool carrier = false;
  bool dhcp = false;
  bool fallback = false;
  bool hotspot_active = false;
  bool wifi_healthy = false;
  bool saved_wifi_candidate = false;
  Sessions sessions = Sessions::kUnknown;
};

struct Decision {
  bool assign_fallback = false;
  Action wireless = Action::kNone;
};

class Policy {
 public:
  Mode GetMode() const { return mode_; }
  Decision Step(int64_t now, const Config& config, const Sample& sample);
  void RetryStarted(int64_t now);
  void RestoreHealthy() { mode_ = Mode::kHealthy; }

 private:
  int64_t started_ = -1;
  int64_t ethernet_since_ = -1;
  int64_t idle_since_ = -1;
  int64_t unhealthy_since_ = -1;
  bool previous_carrier_ = false;
  bool previous_dhcp_ = false;
  Mode mode_ = Mode::kWaiting;
};
