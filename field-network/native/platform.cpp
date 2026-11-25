#include "platform.hpp"
#include <arpa/inet.h>
#include <cerrno>
#include <chrono>
#include <csignal>
#include <cstdio>
#include <cstring>
#include <dirent.h>
#include <fcntl.h>
#include <fstream>
#include <ifaddrs.h>
#include <iomanip>
#include <net/if.h>
#include <poll.h>
#include <sstream>
#include <map>
#include <memory>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>
using Strings = std::vector<std::string>;
namespace {
const std::string bin = "/system/bin/";
auto ticks() { return std::chrono::steady_clock::now(); }
Strings words(const std::string& s) { std::istringstream in(s); Strings out; std::string w; while(in>>w) out.push_back(w); return out; }
std::string ipString(uint32_t ip) {
    in_addr a{htonl(ip)}; char dst[INET_ADDRSTRLEN]; return inet_ntop(AF_INET,&a,dst,sizeof(dst)) ? dst : "";
}
void execute(Strings& args) {
    std::vector<char*> argv;
    for (auto& arg : args) argv.push_back(arg.data());
    argv.push_back(nullptr); execv(argv[0],argv.data()); _exit(127);
}
std::vector<std::string> addresses(const std::string& iface) {
    ifaddrs* addrs=nullptr;
    if(getifaddrs(&addrs)<0) return {};
    std::vector<std::string> values;
    for(auto p=addrs;p;p=p->ifa_next) {
        if(iface != p->ifa_name || !p->ifa_addr || p->ifa_addr->sa_family!=AF_INET || !(p->ifa_flags & IFF_UP)) continue;
        uint32_t ip=ntohl(reinterpret_cast<sockaddr_in*>(p->ifa_addr)->sin_addr.s_addr);
        if (!ip || (ip>>24)==127 || (ip>>16)==0xa9fe) continue;
        values.push_back(ipString(ip));
    }
    freeifaddrs(addrs); return values;
}
std::string addr(const std::string& iface, const std::string& skip = "") {
    for(const auto& value:addresses(iface)) if(value!=skip) return value;
    return {};
}
struct Sockets { bool listener{}; Sessions sessions{Sessions::Idle}; std::string local; };
std::string socketAddress(std::string hex) {
    if(hex.size()!=8 && hex.size()!=32) return {};
    unsigned char raw[16]{};
    for(size_t i=0;i<hex.size();i+=8) {
        char* end{}; auto word=hex.substr(i,8); uint32_t value=strtoul(word.c_str(),&end,16);
        if(*end) return {};
        memcpy(raw+i/2,&value,4);
    }
    char dst[INET6_ADDRSTRLEN]{}; return inet_ntop(hex.size()==8 ? AF_INET : AF_INET6,raw,dst,sizeof(dst))?dst:"";
}
bool authenticated(const std::map<std::string,std::string>& sockets) {
    using Dir=std::unique_ptr<DIR,int(*)(DIR*)>;
    Dir proc(opendir("/proc"),closedir); if(!proc) return false;
    while(auto e=readdir(proc.get())) {
        if(!isdigit(e->d_name[0])) continue;
        auto root="/proc/"+std::string(e->d_name);
        auto title=readFile(root+"/cmdline",4096); title.resize(title.find('\0')==std::string::npos?title.size():title.find('\0'));
        // OpenSSH post-auth child titles include user@pts/N and user@notty.
        // A forwarding-only or differently titled connection still holds the session gate as unknown.
        if(title.rfind("sshd: ",0)!=0 || title.find('@')==std::string::npos) continue;
        Dir fds(opendir((root+"/fd").c_str()),closedir); if(!fds) continue;
        while(auto f=readdir(fds.get())) {
            char target[96]; auto n=readlink((root+"/fd/"+f->d_name).c_str(),target,sizeof(target));
            if(n>0 && sockets.count(std::string(target,n))) return true;
        }
    }
    return false;
}
Sockets sshSockets() {
    Sockets result;
    std::map<std::string,std::string> connected;
    for(const char* path : {"/proc/net/tcp","/proc/net/tcp6"}) {
        std::ifstream in(path); std::string line;
        if(!std::getline(in,line) || line.find("local_address")==std::string::npos) {result.sessions=Sessions::Unknown;return result;}
        while(std::getline(in,line)) {
            auto w=words(line);
            if(w.size()<10) {result.sessions=Sessions::Unknown;return result;}
            auto colon=w[1].find(':');
            if(colon==std::string::npos) {result.sessions=Sessions::Unknown;return result;}
            if(w[1].substr(colon+1)!="0016") continue;
            if(w[3]=="0A") result.listener=true;
            // Include transport-only forwarding, unclassified auth handshakes, and tunnel sockets.
            if(w[3]=="01" || w[3]=="03") {
                auto ip=socketAddress(w[1].substr(0,colon));
                connected.emplace("socket:["+w[9]+"]",ip);
                if(!result.local.empty()) result.local+=",";
                result.local+=ip;
            }
        }
        if(in.bad()) {result.sessions=Sessions::Unknown;return result;}
    }
    if(!connected.empty()) result.sessions=authenticated(connected)?Sessions::Active:Sessions::Unknown;
    return result;
}
Result wifi(Strings args) {
    args.insert(args.begin(),{bin+"cmd","wifi"}); return run(args,5000);
}
bool succeeded(const Result& r) {
    return r.code==0 && r.output.find("Error")==std::string::npos &&
        r.output.find("Exception")==std::string::npos && r.output.find("failed")==std::string::npos &&
        r.output.find("Unknown command")==std::string::npos;
}
bool defaultOn(const Result& routes,const std::string& iface) {
    std::istringstream in(routes.output); std::string line;
    while(std::getline(in,line)) {
        auto w=words(line); if(w.empty() || w.front()!="default") continue;
        for(size_t i=1;i<w.size();++i) if(w[i-1]=="dev" && w[i]==iface) return true;
    }
    return false;
}
Result routes() {return run({bin+"ip","-4","route","show","table","all"});}
bool freeSubnet(const Prefix& candidate,const Result& r,const std::string& ignoreDev="") {
    if(!succeeded(r)) return false;
    std::istringstream in(r.output); std::string line;
    while(std::getline(in,line)) {
        auto w=words(line);
        bool ignored=false;
        for(size_t i=1;i<w.size();++i) if(w[i-1]=="dev" && w[i]==ignoreDev) ignored=true;
        if(ignored || w.empty()) continue;
        size_t first=0;
        if(w[0]=="local" || w[0]=="broadcast" || w[0]=="unreachable" || w[0]=="prohibit" ||
           w[0]=="blackhole" || w[0]=="throw" || w[0]=="unicast" || w[0]=="anycast") ++first;
        if(first==w.size() || w[first]=="default") continue;
        std::string cidr=w[first]; if(cidr.find('/')==std::string::npos) cidr+="/32";
        Prefix other; if(!parsePrefix(cidr,other) || candidate.overlaps(other)) return false;
    }
    return true;
}
std::string apSubnet(const Config& c,const std::string& iface="") {
    auto r=routes(); Prefix fallback; parsePrefix(c.fallback,fallback);
    for(const auto& cidr : Strings{c.apCidr,"192.168.87.1/24","172.27.86.1/24","10.253.86.1/24"}) {
        Prefix p;
        if(parsePrefix(cidr,p) && !p.overlaps(fallback) && freeSubnet(p,r,iface)) return cidr;
    }
    return {};
}
std::string secret() {
    auto path=std::string(stateDir)+"hotspot.psk"; struct stat st{};
    if(lstat(path.c_str(),&st) || !S_ISREG(st.st_mode) || st.st_uid!=0 || (st.st_mode & 0077)) return {};
    auto s=readFile(path,128); while(!s.empty() && (s.back()=='\r'||s.back()=='\n')) s.pop_back();
    if(s.size()<8 || s.size()>63) return {};
    for(unsigned char ch:s) if(ch<32 || ch>126) return {};
    return s;
}
bool forwardGuard(const std::string& iface,bool enable) {
    for(const auto& tool:Strings{"iptables","ip6tables"}) {
        if(tool=="ip6tables" && access("/proc/net/if_inet6",F_OK)!=0) continue;
        for(const auto& dir:Strings{"-i","-o"}) {
            Strings rule{bin+tool,"-w","1","-C","FORWARD",dir,iface,"-m","comment","--comment","rk3566-field-ap","-j","DROP"};
            auto check=run(rule);
            if(check.code==0 && enable) continue;
            if(check.code!=0 && !enable) continue;
            rule[3]=enable?"-I":"-D";if(run(rule).code!=0) return false;
        }
    }
    return true;
}
}
int64_t secondsNow() { return std::chrono::duration_cast<std::chrono::seconds>(ticks().time_since_epoch()).count(); }
Result run(Strings args,unsigned timeoutMs) {
    int fds[2]; if(pipe2(fds,O_CLOEXEC)<0) return {-1,{}};
    pid_t pid=fork();
    if(pid==0) {
        setpgid(0,0); close(fds[0]); dup2(fds[1],STDOUT_FILENO); dup2(fds[1],STDERR_FILENO); close(fds[1]); execute(args);
    }
    close(fds[1]); if(pid<0) {close(fds[0]);return {-1,{}};}
    setpgid(pid,pid); fcntl(fds[0],F_SETFL,O_NONBLOCK);
    auto until=ticks()+std::chrono::milliseconds(timeoutMs); Result r{-1,{}};
    for(;;) {
        char buf[4096]; ssize_t n=read(fds[0],buf,sizeof(buf));
        if(ticks()>=until || (n>0 && r.output.size()+size_t(n)>524288)) {
            kill(-pid,SIGKILL); kill(pid,SIGKILL); waitpid(pid,nullptr,0); break;
        }
        if(n>0) {r.output.append(buf,size_t(n));continue;}
        int st=0; auto done=waitpid(pid,&st,WNOHANG);
        if(done==pid) {
            while((n=read(fds[0],buf,sizeof(buf)))>0 && r.output.size()+size_t(n)<=524288) r.output.append(buf,size_t(n));
            if(n<=0 && WIFEXITED(st)) r.code=WEXITSTATUS(st);
            break;
        }
        if(done<0 && errno!=EINTR) break;
        pollfd fd{fds[0],POLLIN,0}; poll(&fd,1,30);
    }
    close(fds[0]); return r;
}
std::string readFile(const std::string& path,size_t limit) {
    std::ifstream in(path,std::ios::binary); std::string s(limit+1,'\0');
    if(!in) return {};
    in.read(s.data(),s.size()); auto n=in.gcount();
    if(size_t(n)>limit || in.bad()) return {};
    s.resize(n); return s;
}
bool atomicFile(const std::string& path,const std::string& data) {
    std::string tmp=path+".tmp"; int fd=open(tmp.c_str(),O_CREAT|O_TRUNC|O_WRONLY|O_CLOEXEC|O_NOFOLLOW,0600);
    if(fd<0) return false;
    ssize_t n=write(fd,data.data(),data.size()); bool ok=n==ssize_t(data.size()) && fsync(fd)==0;
    close(fd); if(ok && rename(tmp.c_str(),path.c_str())==0) return true;
    unlink(tmp.c_str()); return false;
}
bool Platform::safe() {return sshSockets().sessions==Sessions::Idle;}
Observation Platform::observe(const Config& c) {
    Observation s; auto sockets=sshSockets(); s.sessions=sockets.sessions; s.sshListening=sockets.listener; s.sessionAddresses=sockets.local;
    if(secondsNow()-healthAt>=60) {
        healthAt=secondsNow();
        auto connectivity=run({bin+"dumpsys","connectivity"},3500);
        internet="unknown";
        std::istringstream nets(connectivity.output);std::string line;
        while(connectivity.code==0 && std::getline(nets,line)) {
            if(line.find("NetworkAgentInfo")==std::string::npos || line.find("CONNECTED/CONNECTED")==std::string::npos) continue;
            if(line.find("VALIDATED")!=std::string::npos) {internet="validated";break;}
            internet="unvalidated";
        }
        tailnet="uninstalled";
        if(access("/data/ubuntu/opt/field-tailscale/current/tailscale",X_OK)==0) {
            auto r=run({bin+"chroot","/data/ubuntu","/opt/field-tailscale/current/tailscale","--socket=/run/field-tailscale/tailscaled.sock","status","--json","--peers=false"},3500);
            auto key=r.output.find("\"BackendState\"");
            tailnet="unavailable";
            if(r.code==0 && key!=std::string::npos) {
                auto colon=r.output.find(':',key);auto begin=r.output.find('"',colon);auto end=r.output.find('"',begin+1);
                if(begin!=std::string::npos && end!=std::string::npos && end-begin<64) tailnet=r.output.substr(begin+1,end-begin-1);
            }
        }
    }
    s.internet=internet;s.tailnet=tailnet;
    s.carrier=readFile("/sys/class/net/"+c.eth+"/carrier").rfind("1",0)==0;
    auto backup=c.fallback.substr(0,c.fallback.find('/'));
    s.ethAddress=addr(c.eth,backup); s.dhcp=s.carrier && !s.ethAddress.empty();
    if(s.ethAddress.empty()) s.ethAddress=addr(c.eth);
    s.fallback=s.ethAddress==backup;
    auto status=wifi({"status"}); auto iw=run({bin+"iw","dev"});
    if(!succeeded(status) || !succeeded(iw) || status.output.empty()) return s;
    // Only control the configured radio. An unrelated Wi-Fi AP must not be touched.
    std::istringstream lines(iw.output); std::string line,iface;
    bool radioSeen=false;
    while(std::getline(lines,line)) {
        auto w=words(line); if(w.size()<2) continue;
        if(w[0]=="Interface") {iface=w[1]; if(iface==c.wifi) radioSeen=true;}
        if(iface==c.wifi && w[0]=="type" && w[1]=="AP") {s.ap=true;s.apInterface=iface;}
    }
    s.ready=radioSeen || status.output.find("Wifi is disabled")!=std::string::npos;
    if(s.ap) {
        s.apAddress=addr(s.apInterface);
        auto saved=wifi({"list-networks"}); std::istringstream networkList(saved.output);
        while(succeeded(saved) && std::getline(networkList,line)) {
            auto w=words(line); if(w.size()>=2 && w[0].find_first_not_of("0123456789")==std::string::npos) s.candidate=true;
        }
    } else if(radioSeen) {
        auto link=run({bin+"iw","dev",c.wifi,"link"}); std::istringstream info(link.output);
        while(std::getline(info,line)) {
            auto w=words(line);
            if(w.size()>=2 && w[0]=="freq:") s.frequency=atoi(w[1].c_str());
        }
        s.wifiAddress=addr(c.wifi);
        auto r=routes(); s.wifiHealthy=s.frequency>=2400 && s.frequency<=2500 && !s.wifiAddress.empty() && succeeded(r) && defaultOn(r,c.wifi);
    }
    return s;
}
std::string Platform::startEthernet(const Config& c) {
    if(!if_nametoindex(c.eth.c_str()) || !safe()) return "ethernet bring-up deferred";
    // Android EthernetTracker owns DHCP when link is raised. Never run a second DHCP client.
    return succeeded(run({bin+"ip","link","set","dev",c.eth,"up"})) ? "ethernet requested" : "ethernet bring-up failed";
}
std::string Platform::fallback(const Config& c) {
    Prefix p; parsePrefix(c.fallback,p);
    if(!freeSubnet(p,routes(),c.eth)) return "wired subnet conflict or route inventory unavailable";
    auto probe=run({bin+"busybox","arping","-D","-c","3","-w","4","-I",c.eth,ipString(p.ip)},5500);
    if(probe.code!=0 || probe.output.find("Received 0")==std::string::npos) return "wired address conflict or probe unavailable";
    if(!safe() || !addr(c.eth).empty() || readFile("/sys/class/net/"+c.eth+"/carrier").rfind("1",0)!=0) return "wired assignment deferred";
    return succeeded(run({bin+"ip","addr","add",c.fallback,"dev",c.eth})) ? "wired fallback assigned" : "wired assignment failed";
}
std::string Platform::startAp(const Config& c) {
    auto psk=secret();
    if(psk.empty()) return "hotspot credential unavailable";
    if(apSubnet(c).empty()) return "hotspot subnet unavailable";
    if(!safe()) return "hotspot deferred by SSH";
    if(!forwardGuard(c.wifi,true) || !safe()) {forwardGuard(c.wifi,false); return "hotspot isolation deferred";}
    // cmd wifi takes the key as an argv element. Never copy command lines or output to logs.
    auto r=wifi({"start-softap",c.ssid,"wpa2",psk,"-b","2"});
    if(!succeeded(r)) forwardGuard(c.wifi,false);
    return succeeded(r) ? "hotspot requested" : "hotspot request failed";
}
void Platform::stopDhcp() {
    if(dhcpPid>0) {
        if(waitpid(dhcpPid,nullptr,WNOHANG)==0) {kill(dhcpPid,SIGKILL);waitpid(dhcpPid,nullptr,0);}
        dhcpPid=-1;
    }
    dhcpNetwork.clear();
}
std::string Platform::serviceAp(const Config& c,const Observation& s) {
    if(!s.ap || s.apInterface.empty()) return {};
    auto cidr=apSubnet(c,s.apInterface); Prefix p;
    if(!parsePrefix(cidr,p)) return "hotspot subnet conflict";
    auto gateway=ipString(p.ip);
    bool ownedAddress=false,externalAddress=false;
    for(const auto& value:addresses(s.apInterface)) {
        if(value==gateway) ownedAddress=true; else externalAddress=true;
    }
    if(externalAddress) {
        if(!safe()) return "hotspot DHCP change deferred by SSH";
        stopDhcp();
        if(ownedAddress && !succeeded(run({bin+"ip","addr","del",cidr,"dev",s.apInterface})))
            return "hotspot managed address cleanup failed";
        return "hotspot has externally managed address";
    }
    if(dhcpPid>0 && waitpid(dhcpPid,nullptr,WNOHANG)==0 && dhcpNetwork==cidr && s.apAddress==gateway) return {};
    if(!safe()) return "hotspot DHCP change deferred by SSH";
    if(!forwardGuard(s.apInterface,true)) return "hotspot forwarding isolation failed";
    if(s.apAddress.empty() && !succeeded(run({bin+"ip","addr","add",cidr,"dev",s.apInterface}))) return "hotspot address failed";
    stopDhcp();
    uint32_t lo=(p.ip&p.mask)+1, hi=(p.ip|~p.mask)-1;
    if(p.ip-lo > hi-p.ip) hi=p.ip-1; else lo=p.ip+1;
    Strings args{bin+"dnsmasq","--keep-in-foreground","--conf-file=/dev/null","--port=0","--bind-interfaces",
                 "--interface="+s.apInterface,"--except-interface=lo","--dhcp-authoritative","--pid-file=",
                 "--dhcp-leasefile="+std::string(stateDir)+"dhcp.leases","--dhcp-option=3,"+gateway,"--dhcp-option=6",
                 "--dhcp-range="+ipString(lo)+","+ipString(hi)+","+ipString(p.mask)+",1h"};
    pid_t parent=getpid(); dhcpPid=fork();
    if(dhcpPid==0) {
        prctl(PR_SET_PDEATHSIG,SIGTERM); if(getppid()!=parent) _exit(1);
        int nullfd=open("/dev/null",O_RDWR); if(nullfd>=0) {dup2(nullfd,1); dup2(nullfd,2); close(nullfd);}
        execute(args);
    }
    if(dhcpPid<0) return "hotspot DHCP launch failed";
    dhcpNetwork=cidr; return "hotspot DHCP requested";
}
bool Platform::stopAp(const Config& c) {
    if(!safe() || !succeeded(wifi({"stop-softap"}))) return false;
    stopDhcp();
    forwardGuard(c.wifi,false);
    // The radio may retain its AP address across mode changes.
    for(auto cidr : Strings{c.apCidr,"192.168.87.1/24","172.27.86.1/24","10.253.86.1/24"}) {
        if(addr(c.wifi)==cidr.substr(0,cidr.find('/')) && safe())
            run({bin+"ip","addr","del",cidr,"dev",c.wifi});
    }
    return true;
}
std::string Platform::station(const Config& c) {
    if(!safe()) return "station deferred by SSH";
    if(!succeeded(wifi({"set-wifi-enabled","enabled"}))) return "station enable failed";
    auto r=run({"/vendor/bin/wpa_cli","-i",c.wifi,"set","freq_list",
                "2412 2417 2422 2427 2432 2437 2442 2447 2452 2457 2462 2467 2472 2484"});
    return succeeded(r) && r.output.find("OK")!=std::string::npos ? "2.4 GHz station requested" : "station requested; band restriction unconfirmed";
}
std::string Platform::recoverSsh() {
    auto r=run({bin+"getprop","init.svc.rk3566_sshd"});
    if(!succeeded(r) || r.output.find("stopped")==std::string::npos || !safe()) return "sshd listener missing; awaiting init";
    return succeeded(run({bin+"setprop","ctl.start","rk3566_sshd"})) ? "sshd init start requested" : "sshd init start failed";
}
