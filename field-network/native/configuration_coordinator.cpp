#include "configuration_coordinator.hpp"

namespace {
const std::string kAppliedPath = std::string(kStateDirectory) + "applied.json";
}

void ConfigurationCoordinator::Restore(const std::string& applied_json) {
  configured_ = ParseConfig(applied_json, config_);
  if (configured_) applied_json_ = applied_json;
}

ConfigurationUpdate ConfigurationCoordinator::ApplyDesired(
    const std::string& desired_json, const Observation& observation) {
  Config next;
  bool valid = ParseConfig(desired_json, next);
  if (!valid) return {false, "invalid or missing desired config"};
  if (configured_ &&
      (next.revision <= config_.revision || desired_json == applied_json_)) {
    return {};
  }
  if (observation.sessions != Sessions::kIdle || !ssh_.SessionsIdle()) {
    return {false, "configuration pending session exit"};
  }

  bool wireless_changed =
      configured_ && (config_.wifi_interface != next.wifi_interface ||
                      config_.hotspot_cidr != next.hotspot_cidr ||
                      config_.hotspot_ssid != next.hotspot_ssid);
  bool wired_changed =
      configured_ && (config_.ethernet_interface != next.ethernet_interface ||
                      config_.fallback_cidr != next.fallback_cidr);
  bool completed = true;
  if (wireless_changed && observation.hotspot_active) {
    completed = wireless_.StopHotspot(config_);
  }
  if (completed && wired_changed) completed = wired_.Release(config_);
  if (completed && wired_changed && observation.fallback) {
    completed = wired_.RemoveFallback(config_);
  }
  if (completed && storage_.WriteAtomically(kAppliedPath, desired_json)) {
    config_ = next;
    configured_ = true;
    applied_json_ = desired_json;
    if (wireless_changed) wireless_.ResetForConfiguration();
    if (wired_changed) wired_.ResetForConfiguration();
    return {true, "configuration applied"};
  }
  return {false, "configuration application incomplete"};
}
