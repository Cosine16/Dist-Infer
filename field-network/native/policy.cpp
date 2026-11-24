#include "policy.hpp"
Decision Policy::step(int64_t now, const Config& cfg, const Sample& s) {
    Decision out;
    if (!s.ready) return out;
    if (started < 0) started = now;
    if (ethSince < 0 || s.carrier != previousCarrier || (previousDhcp && !s.dhcp)) ethSince = now;
    previousCarrier = s.carrier;
    previousDhcp = s.dhcp;
    bool expired = now - ethSince >= cfg.wait;
    out.assignFallback = expired && s.carrier && !s.dhcp && !s.fallback && s.sessions == Sessions::Idle;
    if (s.ap && mode != Mode::Hotspot) {
        mode = Mode::Hotspot;
        idleSince = -1;
    }
    if (!s.ap && mode == Mode::Hotspot) {
        mode = Mode::Waiting;
        started = now;
    }
    if (mode == Mode::Hotspot) {
        if (s.sessions != Sessions::Idle) idleSince = -1;
        else {
            if (idleSince < 0) idleSince = now;
            if (s.candidate && now - idleSince >= cfg.idle) out.wireless = Action::TryStation;
        }
    } else if (mode == Mode::Retrying) {
        if (s.wifiHealthy) { mode = Mode::Healthy; badSince = -1; }
        else if (now - started >= cfg.retry && s.sessions == Sessions::Idle)
            out.wireless = Action::StartHotspot;
    } else if (mode == Mode::Healthy) {
        if (s.wifiHealthy) badSince = -1;
        else if (badSince < 0) badSince = now;
        else if (now - badSince >= cfg.failure) { mode = Mode::Waiting; started = now; }
    } else if (!s.dhcp && expired && now - started >= cfg.wait && s.sessions == Sessions::Idle)
        out.wireless = Action::StartHotspot;
    return out;
}
void Policy::retryStarted(int64_t now) { mode = Mode::Retrying; started = now; }
