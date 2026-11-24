#pragma once
#include "policy.hpp"
#include <string>
#include <vector>
#include <sys/types.h>
constexpr const char* stateDir = "/data/vendor/field-network/";
struct Observation : Sample {
    std::string ethAddress, wifiAddress, apAddress, apInterface, sessionAddresses;
    std::string tailnet, internet;
    int frequency{};
    bool sshListening{};
};
struct Result { int code; std::string output; };
Result run(std::vector<std::string>, unsigned timeoutMs = 3000);
std::string readFile(const std::string&, size_t maxSize = 8192);
bool atomicFile(const std::string&, const std::string&);
int64_t secondsNow();
class Platform {
    pid_t dhcpPid{-1};
    std::string dhcpNetwork;
    int64_t healthAt{-60};
    std::string tailnet{"unknown"}, internet{"unknown"};
public:
    Observation observe(const Config&);
    bool safe();
    std::string fallback(const Config&);
    std::string startAp(const Config&);
    std::string serviceAp(const Config&, const Observation&);
    bool stopAp(const Config&);
    std::string station(const Config&);
    std::string startEthernet(const Config&);
    std::string recoverSsh();
    void stopDhcp();
};
