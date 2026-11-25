#include "lease.hpp"
#include "dhcp_hook.hpp"
#include "lease_data.hpp"
#include <climits>
#include <csignal>
#include <cstdlib>
#include <fcntl.h>
#include <sstream>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>
namespace {
const auto offer=std::string(stateDir)+"wired.offer";
std::string env(const char* name) { auto p=getenv(name);return p?p:""; }
bool writeDns(const std::string& names) {
    if(names.empty()) return true;
    pid_t child=fork();
    if(child==0) {
        if(chroot("/data/ubuntu")<0 || chdir("/")<0) _exit(1);
        char target[PATH_MAX]; if(!realpath("/etc/resolv.conf",target)) _exit(1);
        std::string text; std::istringstream in(names); std::string address;
        while(in>>address) {if(!leaseUnicast(address)) _exit(1); text+="nameserver "+address+"\n";}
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
class PlatformLeaseEffects final : public LeaseEffects {
    Platform& platform;
public:
    explicit PlatformLeaseEffects(Platform& value):platform(value) {}
    Result run(const std::vector<std::string>& args) override {return ::run(args);}
    std::string readFile(const std::string& path) override {return ::readFile(path);}
    bool atomicFile(const std::string& path,const std::string& contents) override {return ::atomicFile(path,contents);}
    void removeFile(const std::string& path) override {unlink(path.c_str());}
    int64_t secondsNow() override {return ::secondsNow();}
    bool safe() override {return platform.safe();}
    std::string hookExecutable() override {
        char exe[PATH_MAX];auto n=readlink("/proc/self/exe",exe,sizeof(exe)-1);
        return n>0?std::string(exe,n):std::string{};
    }
    pid_t launchDhcp(const std::string& network,const std::string& executable) override {
        pid_t parent=getpid();pid_t child=fork();
        if(child==0) {
            prctl(PR_SET_PDEATHSIG,SIGTERM);if(getppid()!=parent) _exit(1);
            setenv("FIELD_NETWORK_DHCP","1",1);
            execl("/system/bin/busybox","busybox","udhcpc","-f","-t","2","-T","2","-A","15","-i",network.c_str(),"-s",executable.c_str(),nullptr);
            _exit(127);
        }
        return child;
    }
    bool childExited(pid_t pid) override {return waitpid(pid,nullptr,WNOHANG)==pid;}
    void stopChild(pid_t pid) override {
        if(waitpid(pid,nullptr,WNOHANG)==0) {kill(pid,SIGKILL);waitpid(pid,nullptr,0);}
    }
    bool updateDns(const std::string& names) override {return writeDns(names);}
};
}
int dhcpHook(const std::string& event) {
    if(geteuid()!=0 || env("FIELD_NETWORK_DHCP")!="1") return 1;
    DhcpHookInput input{env("interface"),env("ip"),env("subnet"),env("router"),env("dns")};
    auto result=handleDhcpHook(event,input);
    if(!result.offer) return result.code;
    return atomicFile(offer,*result.offer)?0:1;
}
std::string WiredLease::tick(const Config& cfg,const Observation& s,Platform& platform) {
    PlatformLeaseEffects effects(platform);return tick(cfg,s,effects);
}
bool WiredLease::release(const Config& cfg,Platform& platform) {
    PlatformLeaseEffects effects(platform);return release(cfg,effects);
}
