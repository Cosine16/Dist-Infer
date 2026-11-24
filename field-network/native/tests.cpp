#include "policy.hpp"
#include <cstdio>
#include <cstdlib>
#define CHECK(expr) do { if(!(expr)) {std::fprintf(stderr,"line %d: %s\n",__LINE__,#expr);std::exit(1);} } while(false)
int main() {
    Config c;
    std::string json=R"({"version":1,"revision":12,"ethernetInterface":"eth0","wifiInterface":"wlan0","fallbackCidr":"192.168.137.203/24","hotspotCidr":"192.168.86.1/24","hotspotSsid":"RK3566-Field","dhcpWaitSeconds":45,"hotspotIdleSeconds":300,"staRetrySeconds":30,"linkFailureSeconds":30})";
    CHECK(parseConfig(json,c)); CHECK(c.revision==12);
    auto invalid=json; invalid.replace(invalid.find("192.168.86.1"),12,"192.168.137.1");
    CHECK(!parseConfig(invalid,c)); CHECK(!parseConfig(json+"x",c));
    CHECK(!parseConfig(json.substr(0,json.size()-1)+",\"version\":1}",c));
    Sample s; s.ready=true; s.sessions=Sessions::Idle;
    Policy p; CHECK(p.step(0,c,s).wireless==Action::None);
    CHECK(p.step(44,c,s).wireless==Action::None);
    s.sessions=Sessions::Active; CHECK(p.step(45,c,s).wireless==Action::None);
    s.sessions=Sessions::Unknown; CHECK(p.step(46,c,s).wireless==Action::None);
    s.sessions=Sessions::Idle; CHECK(p.step(47,c,s).wireless==Action::StartHotspot);
    s.ap=true; p.step(48,c,s); CHECK(p.step(348,c,s).wireless==Action::None);
    s.candidate=true; s.sessions=Sessions::Active; p.step(349,c,s);
    s.sessions=Sessions::Idle; p.step(350,c,s); CHECK(p.step(649,c,s).wireless==Action::None);
    CHECK(p.step(650,c,s).wireless==Action::TryStation);
    p.retryStarted(650); s.ap=false;
    CHECK(p.step(679,c,s).wireless==Action::None); CHECK(p.step(680,c,s).wireless==Action::StartHotspot);
    s.wifiHealthy=true; CHECK(p.step(681,c,s).wireless==Action::None); CHECK(p.mode==Mode::Healthy);
    CHECK(p.step(10000,c,s).wireless==Action::None); s.wifiHealthy=false;
    p.step(10001,c,s); CHECK(p.step(10030,c,s).wireless==Action::None); CHECK(p.mode==Mode::Healthy);
    p.step(10031,c,s); CHECK(p.mode==Mode::Waiting); CHECK(p.step(10075,c,s).wireless==Action::None);
    CHECK(p.step(10076,c,s).wireless==Action::StartHotspot);
    Policy w; s.carrier=true; w.step(0,c,s); auto d=w.step(45,c,s);
    CHECK(d.assignFallback && d.wireless==Action::StartHotspot);
    s.fallback=true; CHECK(!w.step(46,c,s).assignFallback); s.dhcp=true;
    CHECK(w.step(47,c,s).wireless==Action::None); s.carrier=false; s.dhcp=false; s.fallback=false;
    CHECK(w.step(48,c,s).wireless==Action::None); CHECK(w.step(92,c,s).wireless==Action::None);
    CHECK(w.step(93,c,s).wireless==Action::StartHotspot);
}
