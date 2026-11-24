#pragma once
#include <cstdint>
#include <string>
struct Config {
    int revision = 1, wait = 45, idle = 300, retry = 30, failure = 30;
    std::string eth = "eth0", wifi = "wlan0", fallback = "192.168.137.203/24";
    std::string apCidr = "192.168.86.1/24", ssid = "RK3566-Field";
};
bool parseConfig(const std::string&, Config&);
struct Prefix {
    uint32_t ip{}, mask{};
    unsigned bits{};
    bool overlaps(Prefix other) const { return ((ip ^ other.ip) & mask & other.mask) == 0; }
};
bool parsePrefix(const std::string&, Prefix&);
enum class Sessions { Unknown, Active, Idle };
enum class Mode { Waiting, Hotspot, Retrying, Healthy };
enum class Action { None, StartHotspot, TryStation };
struct Sample {
    bool ready{}, carrier{}, dhcp{}, fallback{}, ap{}, wifiHealthy{}, candidate{};
    Sessions sessions = Sessions::Unknown;
};
struct Decision { bool assignFallback{}; Action wireless = Action::None; };
class Policy {
    int64_t started{-1}, ethSince{-1}, idleSince{-1}, badSince{-1};
    bool previousCarrier{}, previousDhcp{};
public:
    Mode mode = Mode::Waiting;
    Decision step(int64_t now, const Config&, const Sample&);
    void retryStarted(int64_t now);
    void restoreHealthy() { mode = Mode::Healthy; }
};
