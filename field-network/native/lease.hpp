#pragma once
#include "platform.hpp"

int dhcpHook(const std::string& event);

class LeaseEffects {
public:
    virtual ~LeaseEffects() = default;
    virtual Result run(const std::vector<std::string>& args) = 0;
    virtual std::string readFile(const std::string& path) = 0;
    virtual bool atomicFile(const std::string& path, const std::string& contents) = 0;
    virtual void removeFile(const std::string& path) = 0;
    virtual int64_t secondsNow() = 0;
    virtual bool safe() = 0;
    virtual std::string hookExecutable() = 0;
    virtual pid_t launchDhcp(const std::string& iface, const std::string& executable) = 0;
    virtual bool childExited(pid_t pid) = 0;
    virtual void stopChild(pid_t pid) = 0;
    virtual bool updateDns(const std::string& names) = 0;
};

class WiredLease {
    int64_t lastStart{-30};
    pid_t pid{-1};
    std::string iface;
    bool clean(const Config&,LeaseEffects&);
public:
    std::string tick(const Config&,const Observation&,Platform&);
    std::string tick(const Config&,const Observation&,LeaseEffects&);
    bool release(const Config&,Platform&);
    bool release(const Config&,LeaseEffects&);
};
