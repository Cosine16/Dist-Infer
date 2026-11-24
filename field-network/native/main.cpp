#include "platform.hpp"
#include "lease.hpp"
#include <cstdio>
#include <fcntl.h>
#include <linux/netlink.h>
#include <linux/rtnetlink.h>
#include <poll.h>
#include <sstream>
#include <sys/file.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>
namespace {
std::string at(const char* name) {return std::string(stateDir)+name;}
std::string quote(const std::string& s) {
    std::string out="\"";
    for(unsigned char c:s) {
        if(c=='"'||c=='\\') out+='\\';
        if(c>=32 && c<127) out+=static_cast<char>(c);
    }
    return out+"\"";
}
const char* modeName(Mode m) {
    switch(m) {
    case Mode::Hotspot:return "hotspot";case Mode::Retrying:return "retrying";
    case Mode::Healthy:return "healthy";default:return "waiting";
    }
}
std::string status(const Observation& s,Mode mode,int revision,const std::string& reason) {
    std::ostringstream o; o << std::boolalpha << "{\"ethernetCarrier\":" << s.carrier
      << ",\"ethernetAddress\":" << quote(s.ethAddress) << ",\"wifiAddress\":" << quote(s.wifiAddress)
      << ",\"wifiFrequencyMHz\":" << s.frequency << ",\"hotspotActive\":" << s.ap
      << ",\"hotspotAddress\":" << quote(s.apAddress) << ",\"sshListening\":" << s.sshListening
      << ",\"sessionState\":" << quote(s.sessions==Sessions::Unknown?"unknown":s.sessions==Sessions::Idle?"idle":"active")
      << ",\"sessionLocalAddresses\":" << quote(s.sessionAddresses)
      << ",\"tailnetState\":" << quote(s.tailnet) << ",\"androidInternetValidation\":" << quote(s.internet)
      << ",\"mode\":" << quote(modeName(mode)) << ",\"ready\":" << s.ready
      << ",\"appliedRevision\":" << revision << ",\"reason\":" << quote(reason) << "}\n"; return o.str();
}
int eventSocket() {
    int fd=socket(AF_NETLINK,SOCK_RAW|SOCK_CLOEXEC|SOCK_NONBLOCK,NETLINK_ROUTE);
    if(fd<0) return -1;
    sockaddr_nl addr{}; addr.nl_family=AF_NETLINK; addr.nl_groups=RTMGRP_LINK|RTMGRP_IPV4_IFADDR|RTMGRP_IPV4_ROUTE;
    if(bind(fd,reinterpret_cast<sockaddr*>(&addr),sizeof(addr))<0) {close(fd);return -1;}
    return fd;
}
void waitNext(int fd) {
    pollfd p{fd,POLLIN,0};
    if(poll(&p,1,5000)>0) {
        char data[8192]; for(int i=0;i<32 && recv(fd,data,sizeof(data),MSG_DONTWAIT)>0;++i) {}
        poll(nullptr,0,500);
    }
}
}
int main(int argc,char** argv) {
    if(argc==2 && argv[1][0]!='-') return dhcpHook(argv[1]);
    if(argc!=2 || (std::string(argv[1])!="--run" && std::string(argv[1])!="--observe")) {
        fputs("usage: field-networkd --observe | --run\n",stderr); return 2;
    }
    Platform platform; WiredLease leased; Config cfg;
    auto desired=readFile(at("config.json"));
    if(std::string(argv[1])=="--observe") {
        bool valid=parseConfig(desired,cfg); auto s=platform.observe(cfg);
        fputs(status(s,s.ap?Mode::Hotspot:Mode::Waiting,0,valid?"observation":"observing default interfaces").c_str(),stdout); return 0;
    }
    int lock=open(at("daemon.lock").c_str(),O_CLOEXEC|O_NOFOLLOW|O_CREAT|O_RDWR,0600);
    if(lock<0 || flock(lock,LOCK_EX|LOCK_NB)<0) return 1;
    int events=eventSocket();
    std::string applied=readFile(at("applied.json")); bool configured=parseConfig(applied,cfg);
    Policy policy, wiredPolicy;
    std::string boot=readFile("/proc/sys/kernel/random/boot_id"),reason="started";
    if(configured && !boot.empty() && readFile(at("healthy.boot"))==boot+std::to_string(cfg.revision)) policy.restoreHealthy();
    bool initEth=false, initWifi=false;
    int64_t lastSsh=-60,lastAp=-15,lastFallback=-30,lastService=-10,lastInit=-10;
    std::string lastStatus;
    for(;;) {
        desired=readFile(at("config.json"));
        Config next; bool valid=parseConfig(desired,next);
        auto s=platform.observe(cfg);
        if(valid && (!configured || (next.revision>cfg.revision && desired!=applied))) {
            if(s.sessions!=Sessions::Idle || !platform.safe()) reason="configuration pending session exit";
            else {
                bool radioChange=configured && (cfg.wifi!=next.wifi || cfg.apCidr!=next.apCidr || cfg.ssid!=next.ssid);
                bool wiredChange=configured && (cfg.eth!=next.eth || cfg.fallback!=next.fallback);
                bool done=true;
                if(radioChange && s.ap) done=platform.stopAp(cfg);
                if(done && wiredChange) done=leased.release(cfg,platform);
                if(done && wiredChange && s.fallback) done=platform.safe() &&
                    run({"/system/bin/ip","addr","del",cfg.fallback,"dev",cfg.eth}).code==0;
                if(done && atomicFile(at("applied.json"),desired)) {
                    cfg=next; configured=true; applied=desired; reason="configuration applied";
                    if(radioChange) {policy=Policy{};initWifi=false;}
                    if(wiredChange) {initEth=false;wiredPolicy=Policy{};}
                    s=platform.observe(cfg);
                } else reason="configuration application incomplete";
            }
        } else if(!valid) reason="invalid or missing desired config";
        auto now=secondsNow();
        if(configured && !s.sshListening && now-lastSsh>=60) {lastSsh=now;reason=platform.recoverSsh();}
        if(configured) {
            if(s.sessions==Sessions::Idle && now-lastInit>=10) {
                lastInit=now;
                if(!initEth) { reason=platform.startEthernet(cfg); initEth=reason=="ethernet requested"; }
                if(!initWifi && s.ready) {
                    if(s.ap || s.wifiHealthy) initWifi=true;
                    else { reason=platform.station(cfg); initWifi=reason=="2.4 GHz station requested"; }
                }
            }
            auto decision=policy.step(now,cfg,s);
            Sample wired=s; wired.ready=s.carrier;
            auto wiredDecision=wiredPolicy.step(now,cfg,wired);
            auto leaseNote=leased.tick(cfg,s,platform);if(!leaseNote.empty()) reason=leaseNote;
            if(!s.carrier) wiredPolicy=Policy{};
            if(wiredDecision.assignFallback && now-lastFallback>=30) {lastFallback=now;reason=platform.fallback(cfg);}
            if(decision.wireless!=Action::None && now-lastAp>=15) {
                lastAp=now;
                if(decision.wireless==Action::StartHotspot) reason=platform.startAp(cfg);
                else if(platform.stopAp(cfg)) {policy.retryStarted(secondsNow());reason=platform.station(cfg);}
                else reason="hotspot stop deferred or failed";
            } else if(s.ap && now-lastService>=10) {
                lastService=now; auto note=platform.serviceAp(cfg,s); if(!note.empty()) reason=note;
            } else if(!s.ap) platform.stopDhcp();
            auto marker=boot+std::to_string(cfg.revision);
            if(!boot.empty() && policy.mode==Mode::Healthy && readFile(at("healthy.boot"))!=marker) atomicFile(at("healthy.boot"),marker);
            if(policy.mode!=Mode::Healthy) unlink(at("healthy.boot").c_str());
        }
        auto report=status(s,policy.mode,configured?cfg.revision:0,reason);
        if(report!=lastStatus && atomicFile(at("status.json"),report)) lastStatus=report;
        waitNext(events);
    }
}
