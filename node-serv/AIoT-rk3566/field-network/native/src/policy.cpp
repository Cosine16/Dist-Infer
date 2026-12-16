#include "policy.hpp"

Decision Policy::Step(int64_t now, const Config& config, const Sample& sample) {
  Decision decision;
  if (!sample.ready) return decision;
  if (started_ < 0) started_ = now;
  if (ethernet_since_ < 0 || sample.carrier != previous_carrier_ ||
      (previous_dhcp_ && !sample.dhcp)) {
    ethernet_since_ = now;
  }
  previous_carrier_ = sample.carrier;
  previous_dhcp_ = sample.dhcp;
  bool expired = now - ethernet_since_ >= config.dhcp_wait_seconds;
  decision.assign_fallback = expired && sample.carrier && !sample.dhcp &&
                             !sample.fallback &&
                             sample.sessions == Sessions::kIdle;
  if (sample.hotspot_active && mode_ != Mode::kHotspot) {
    mode_ = Mode::kHotspot;
    idle_since_ = -1;
  }
  if (!sample.hotspot_active && mode_ == Mode::kHotspot) {
    mode_ = Mode::kWaiting;
    started_ = now;
  }
  if (mode_ == Mode::kHotspot) {
    if (sample.sessions != Sessions::kIdle) {
      idle_since_ = -1;
    } else {
      if (idle_since_ < 0) idle_since_ = now;
      if (sample.saved_wifi_candidate &&
          now - idle_since_ >= config.hotspot_idle_seconds) {
        decision.wireless = Action::kTryStation;
      }
    }
  } else if (mode_ == Mode::kRetrying) {
    if (sample.wifi_healthy) {
      mode_ = Mode::kHealthy;
      unhealthy_since_ = -1;
    } else if (now - started_ >= config.sta_retry_seconds &&
               sample.sessions == Sessions::kIdle) {
      decision.wireless = Action::kStartHotspot;
    }
  } else if (mode_ == Mode::kHealthy) {
    if (sample.wifi_healthy) {
      unhealthy_since_ = -1;
    } else if (unhealthy_since_ < 0) {
      unhealthy_since_ = now;
    } else if (now - unhealthy_since_ >= config.link_failure_seconds) {
      mode_ = Mode::kWaiting;
      started_ = now;
    }
  } else if (!sample.dhcp && expired &&
             now - started_ >= config.dhcp_wait_seconds &&
             sample.sessions == Sessions::kIdle) {
    decision.wireless = Action::kStartHotspot;
  }
  return decision;
}

void Policy::RetryStarted(int64_t now) {
  mode_ = Mode::kRetrying;
  started_ = now;
}
