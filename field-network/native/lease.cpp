#include "lease.hpp"
#include "lease_data.hpp"
#include <sstream>
namespace {
const auto offer=std::string(stateDir)+"wired.offer", owned=std::string(stateDir)+"wired.owned";
const std::string ip="/system/bin/ip";
constexpr const char* metric="42700";
constexpr const char* proto="186";
bool hasTokenPair(const std::string& line,const std::string& a,const std::string& b) {
    std::istringstream in(line);std::string prev,cur;
    while(in>>cur) {if(prev==a && cur==b) return true;prev=cur;} return false;
}
bool hasAddress(LeaseEffects& effects,const std::string& iface,const std::string& cidr) {
    auto r=effects.run({ip,"-o","-4","addr","show","dev",iface});
    return r.code==0 && hasTokenPair(r.output,"inet",cidr);
}
bool hasRoute(LeaseEffects& effects,const Lease& l) {
    auto r=effects.run({ip,"-4","route","show","table","main","default","dev",l.iface});
    std::istringstream lines(r.output);std::string line;
    while(r.code==0 && std::getline(lines,line)) if(hasTokenPair(line,"via",l.router)) return true;
    return false;
}
}
bool WiredLease::clean(const Config& cfg,LeaseEffects& effects) {
    Lease old; if(!old.read(effects.readFile(owned))) return true;
    if(old.iface!=cfg.eth || !effects.safe()) return false;
    if(!old.router.empty()) effects.run({ip,"route","del","default","via",old.router,"dev",old.iface,"proto",proto,"metric",metric});
    if(!old.cidr.empty() && hasAddress(effects,old.iface,old.cidr)) {
        if(!effects.safe()) return false;
        if(effects.run({ip,"addr","del",old.cidr,"dev",old.iface}).code!=0) return false;
    }
    effects.removeFile(owned);return true;
}
bool WiredLease::release(const Config& cfg,LeaseEffects& effects) {
    if(!effects.safe()) return false;
    if(pid>0) {effects.stopChild(pid);pid=-1;}
    iface.clear();effects.removeFile(offer);return clean(cfg,effects);
}
std::string WiredLease::tick(const Config& cfg,const Observation& s,LeaseEffects& effects) {
    if(!s.carrier) {
        if((pid>0 || !effects.readFile(owned).empty()) && s.sessions==Sessions::Idle) release(cfg,effects);
        return {};
    }
    if(pid>0 && effects.childExited(pid)) {pid=-1;iface.clear();}
    if(pid<0 && effects.secondsNow()-lastStart>=15 && s.sessions==Sessions::Idle) {
        lastStart=effects.secondsNow();
        auto main=effects.run({ip,"-4","route","show","table","main","default","dev",cfg.eth});
        // Defer to a functioning Android DHCP client. A prior managed lease needs renewing after restart.
        if(!s.dhcp || main.output.empty() || !effects.readFile(owned).empty()) {
            if(!effects.safe()) return {};
            auto executable=effects.hookExecutable();if(executable.empty()) return "DHCP hook path unavailable";
            effects.removeFile(offer);pid=effects.launchDhcp(cfg.eth,executable);
            if(pid<0) return "wired DHCP client launch failed";
            iface=cfg.eth;return "wired DHCP requested";
        }
    }
    Lease l; if(pid<0 || !l.read(effects.readFile(offer)) || l.iface!=cfg.eth || !effects.safe()) return {};
    if(l.cidr.empty()) {clean(cfg,effects);return {};}
    Prefix p;if(!parsePrefix(l.cidr,p)) return "invalid DHCP offer";
    Lease old;old.read(effects.readFile(owned));
    if(old.iface==l.iface && ((!old.cidr.empty() && old.cidr!=l.cidr) || (!old.router.empty() && old.router!=l.router))) {
        if(!clean(cfg,effects)) return "DHCP change deferred";
        old=Lease{};
    }
    bool existing=hasAddress(effects,cfg.eth,l.cidr);
    if(!existing) {
        if(!effects.safe()) return {};
        if(effects.run({ip,"addr","add",l.cidr,"dev",cfg.eth}).code!=0) return "DHCP address failed";
    }
    Lease record{cfg.eth,existing && old.cidr!=l.cidr?"":l.cidr,old.router,{}};
    // Keep the Android policy tables and higher-priority routes intact.
    if(!l.router.empty() && !hasRoute(effects,l)) {
        if(!effects.safe()) return {};
        if(effects.run({ip,"route","add","default","via",l.router,"dev",cfg.eth,"src",l.cidr.substr(0,l.cidr.find('/')),"proto",proto,"metric",metric}).code!=0)
            { effects.atomicFile(owned,record.serialize());return "wired main route failed"; }
        record.router=l.router;
    }
    auto serialized=record.serialize();bool changed=effects.readFile(owned)!=serialized;
    if(changed && !effects.atomicFile(owned,serialized)) return "wired lease record write failed";
    if(!effects.updateDns(l.dns)) return "Ubuntu DNS update failed";
    return changed?"wired DHCP lease applied":"";
}
