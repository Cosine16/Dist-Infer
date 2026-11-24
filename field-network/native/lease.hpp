#pragma once
#include "platform.hpp"
int dhcpHook(const std::string& event);
class WiredLease {
    int64_t lastStart{-30};
    pid_t pid{-1};
    std::string iface;
    bool clean(const Config&,Platform&);
public:
    std::string tick(const Config&,const Observation&,Platform&);
    bool release(const Config&,Platform&);
};
