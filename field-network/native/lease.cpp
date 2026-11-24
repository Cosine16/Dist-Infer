#include "lease.hpp"
#include <arpa/inet.h>
#include <climits>
#include <cstdlib>
#include <fcntl.h>
#include <sstream>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>
namespace {
const auto offer=std::string(stateDir)+"wired.offer", owned=std::string(stateDir)+"wired.owned";
const std::string ip="/system/bin/ip";
constexpr const char* metric="42700";
constexpr const char* proto="186";
std::string env(const char* name) { auto p=getenv(name);return p?p:""; }
bool ipv4(const std::string& v,uint32_t& value) {
    in_addr a{}; if(inet_pton(AF_INET,v.c_str(),&a)!=1) return false;
    value=ntohl(a.s_addr);return true;
}
bool unicast(const std::string& v) {
    uint32_t a=0; return ipv4(v,a) && a!=0 && a>>24 && a>>24!=127 && a>>28<14;
}
std::string first(const std::string& line) {std::istringstream in(line);std::string v;in>>v;return v;}
struct Lease {
    std::string iface,cidr,router,dns;
    bool read(const std::string& wire) {
        std::istringstream in(wire);
        return std::getline(in,iface) && std::getline(in,cidr) && std::getline(in,router) && std::getline(in,dns);
    }
    std::string serialize() const {return iface+"\n"+cidr+"\n"+router+"\n"+dns+"\n";}
};
bool writeDns(const std::string& names) {
    if(names.empty()) return true;
    pid_t child=fork();
    if(child==0) {
        if(chroot("/data/ubuntu")<0 || chdir("/")<0) _exit(1);
        char target[PATH_MAX]; if(!realpath("/etc/resolv.conf",target)) _exit(1);
        std::string text; std::istringstream in(names); std::string address;
        while(in>>address) {if(!unicast(address)) _exit(1); text+="nameserver "+address+"\n";}
        if(readFile(target)==text) _exit(0);
        struct stat st{}; if(stat(target,&st)<0 || !S_ISREG(st.st_mode)) _exit(1);
        // Preserve resolv.conf symlinks by replacing their target inside the chroot.
        auto tmp=std::string(target)+".field-network.tmp";
        int fd=open(tmp.c_str(),O_CREAT|O_EXCL|O_CLOEXEC|O_WRONLY,st.st_mode&0777);
        if(fd<0) _exit(1);
        bool ok=write(fd,text.data(),text.size())==ssize_t(text.size()) && fsync(fd)==0;
        close(fd);
        if(!ok || rename(tmp.c_str(),target)<0) {unlink(tmp.c_str());_exit(1);}
        _exit(0);
    }
    int status=0;return child>0 && waitpid(child,&status,0)==child && WIFEXITED(status) && WEXITSTATUS(status)==0;
}
bool hasTokenPair(const std::string& line,const std::string& a,const std::string& b) {
    std::istringstream in(line);std::string prev,cur;
    while(in>>cur) {if(prev==a && cur==b) return true;prev=cur;} return false;
}
bool hasAddress(const std::string& iface,const std::string& cidr) {
    auto r=run({ip,"-o","-4","addr","show","dev",iface}); return r.code==0 && hasTokenPair(r.output,"inet",cidr);
}
bool hasRoute(const Lease& l) {
    auto r=run({ip,"-4","route","show","table","main","default","dev",l.iface});
    std::istringstream lines(r.output);std::string line;
    while(r.code==0 && std::getline(lines,line)) if(hasTokenPair(line,"via",l.router)) return true;
    return false;
}
}
int dhcpHook(const std::string& event) {
    if(geteuid()!=0 || env("FIELD_NETWORK_DHCP")!="1") return 1;
    auto iface=env("interface");
    if(event=="deconfig" || event=="nak") return atomicFile(offer,iface+"\n\n\n\n")?0:1;
    if(event!="renew" && event!="bound") return 0;
    uint32_t mask; auto a=env("ip");
    if(!unicast(a) || !ipv4(env("subnet"),mask) || !mask || ((~mask+1)&~mask)!=0) return 1;
    auto cidr=a+"/"+std::to_string(__builtin_popcount(mask)); Prefix p;parsePrefix(cidr,p);
    auto router=first(env("router"));uint32_t gateway;
    if(!unicast(router) || !ipv4(router,gateway) || ((gateway^p.ip)&mask)) router.clear();
    std::istringstream servers(env("dns"));std::string entry,validated;
    for(int i=0;i<3 && servers>>entry;++i) {if(unicast(entry)) validated+=(validated.empty()?"":" ")+entry;}
    return atomicFile(offer,Lease{iface,cidr,router,validated}.serialize())?0:1;
}
bool WiredLease::clean(const Config& cfg,Platform& platform) {
    Lease old; if(!old.read(readFile(owned))) return true;
    if(old.iface!=cfg.eth || !platform.safe()) return false;
    if(!old.router.empty()) run({ip,"route","del","default","via",old.router,"dev",old.iface,"proto",proto,"metric",metric});
    if(!old.cidr.empty() && hasAddress(old.iface,old.cidr) &&
       run({ip,"addr","del",old.cidr,"dev",old.iface}).code!=0) return false;
    unlink(owned.c_str());return true;
}
bool WiredLease::release(const Config& cfg,Platform& platform) {
    if(!platform.safe()) return false;
    if(pid>0) {if(waitpid(pid,nullptr,WNOHANG)==0) {kill(pid,SIGKILL);waitpid(pid,nullptr,0);}pid=-1;}
    iface.clear();unlink(offer.c_str());return clean(cfg,platform);
}
std::string WiredLease::tick(const Config& cfg,const Observation& s,Platform& platform) {
    if(!s.carrier) {
        if((pid>0 || !readFile(owned).empty()) && s.sessions==Sessions::Idle) release(cfg,platform);
        return {};
    }
    if(pid>0 && waitpid(pid,nullptr,WNOHANG)==pid) {pid=-1;iface.clear();}
    if(pid<0 && secondsNow()-lastStart>=15 && s.sessions==Sessions::Idle) {
        lastStart=secondsNow();
        auto main=run({ip,"-4","route","show","table","main","default","dev",cfg.eth});
        // Defer to a functioning Android DHCP client. A prior managed lease needs renewing after restart.
        if(!s.dhcp || main.output.empty() || !readFile(owned).empty()) {
            char exe[PATH_MAX];auto n=readlink("/proc/self/exe",exe,sizeof(exe)-1);if(n<=0) return "DHCP hook path unavailable";exe[n]=0;
            unlink(offer.c_str());pid_t parent=getpid();pid=fork();
            if(pid==0) {
                prctl(PR_SET_PDEATHSIG,SIGTERM);if(getppid()!=parent) _exit(1);
                setenv("FIELD_NETWORK_DHCP","1",1);
                execl("/system/bin/busybox","busybox","udhcpc","-f","-t","2","-T","2","-A","15","-i",cfg.eth.c_str(),"-s",exe,nullptr);
                _exit(127);
            }
            if(pid<0) return "wired DHCP client launch failed";
            iface=cfg.eth;return "wired DHCP requested";
        }
    }
    Lease l; if(pid<0 || !l.read(readFile(offer)) || l.iface!=cfg.eth || !platform.safe()) return {};
    if(l.cidr.empty()) {clean(cfg,platform);return {};}
    Prefix p;if(!parsePrefix(l.cidr,p)) return "invalid DHCP offer";
    Lease old;old.read(readFile(owned));
    if(old.iface==l.iface && ((!old.cidr.empty() && old.cidr!=l.cidr) || (!old.router.empty() && old.router!=l.router))) {
        if(!clean(cfg,platform)) return "DHCP change deferred";
        old=Lease{};
    }
    bool existing=hasAddress(cfg.eth,l.cidr);
    if(!existing && run({ip,"addr","add",l.cidr,"dev",cfg.eth}).code!=0) return "DHCP address failed";
    Lease record{cfg.eth,existing && old.cidr!=l.cidr?"":l.cidr,old.router,{}};
    // Keep the Android policy tables and higher-priority routes intact.
    if(!l.router.empty() && !hasRoute(l)) {
        if(run({ip,"route","add","default","via",l.router,"dev",cfg.eth,"src",l.cidr.substr(0,l.cidr.find('/')),"proto",proto,"metric",metric}).code!=0)
            { atomicFile(owned,record.serialize());return "wired main route failed"; }
        record.router=l.router;
    }
    auto serialized=record.serialize();bool changed=readFile(owned)!=serialized;
    if(changed && !atomicFile(owned,serialized)) return "wired lease record write failed";
    if(!writeDns(l.dns)) return "Ubuntu DNS update failed";
    return changed?"wired DHCP lease applied":"";
}
