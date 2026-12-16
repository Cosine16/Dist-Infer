#pragma once

#include <cstdint>
#include <string>

/** @brief 已解析的现场网络配置；时间字段的单位为秒。 */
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

/**
 * @brief SSH session evidence used by recovery safety gates.
 * @details Unknown is fail-closed: unreadable or unclassified sessions must not
 *          become idle. Only kIdle permits actions that may interrupt SSH.
 * @note Shared evidence is the workflow regressions stop-session-deferral-inactive-retry
 *       and transition-dhcp-stop-session, plus the wired-lease scenario where a
 *       session changes before address deletion. See the [Native maintainer guide](../../../../../docs/guides/native-maintainer.md).
 */
enum class Sessions { kUnknown, kActive, kIdle };
/** @brief 无线恢复策略所处阶段。 */
enum class Mode { kWaiting, kHotspot, kRetrying, kHealthy };
/** @brief 策略请求执行的无线动作。 */
enum class Action { kNone, kStartHotspot, kTryStation };

/** @brief 策略判断所需的网络与会话快照。 */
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

/** @brief 一次策略计算产生的有线和无线动作建议。 */
struct Decision {
  bool assign_fallback = false;
  Action wireless = Action::kNone;
};

/**
 * @brief Computes recovery actions from observations without modifying the system.
 * @details A not-ready sample produces no action and leaves every timer untouched.
 *          Thresholds include the exact configured boundary. Mode changes reset only
 *          the timestamps owned by that transition; callers use the same monotonic
 *          time source for Step and RetryStarted.
 */
class Policy {
 public:
  Mode GetMode() const { return mode_; }
  /**
   * @brief Advances policy state and returns at most the currently safe actions.
   * @param now Elapsed monotonic seconds; all configured durations use the same unit.
   */
  Decision Step(int64_t now, const Config& config, const Sample& sample);
  /** @brief Enters STA retrying and starts its retry window at monotonic now seconds. */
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
