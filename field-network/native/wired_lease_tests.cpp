#include "lease.hpp"

#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <map>
#include <string>
#include <vector>

#define CHECK(expr) do { if (!(expr)) { \
    std::fprintf(stderr, "line %d: %s\n", __LINE__, #expr); \
    std::exit(1); \
} } while (false)

namespace {
const std::string offerPath = std::string(stateDir) + "wired.offer";
const std::string ownedPath = std::string(stateDir) + "wired.owned";

std::string joined(const std::vector<std::string>& args) {
    std::string result;
    for (const auto& arg : args) {
        if (!result.empty()) result += " ";
        result += arg;
    }
    return result;
}

class FakeEffects final : public LeaseEffects {
public:
    std::map<std::string, std::string> files;
    std::vector<std::string> commands;
    std::vector<std::string> failedCommands;
    std::vector<bool> safety{true};
    size_t safeCalls = 0;
    std::string address;
    std::string routes;
    std::string hook = "/data/vendor/field-network/bin/field-networkd";
    bool writeResult = true;
    int writeAttempts = 0;
    bool dnsResult = true;
    int dnsCalls = 0;
    std::string dns;
    int64_t now = 100;
    pid_t launchResult = -1;
    int launchCalls = 0;
    bool exited = false;
    std::vector<pid_t> stopped;

    Result run(const std::vector<std::string>& args) override {
        auto command = joined(args);
        commands.push_back(command);
        if (std::find(failedCommands.begin(), failedCommands.end(), command) != failedCommands.end())
            return {1, {}};
        if (command == "/system/bin/ip -o -4 addr show dev eth0")
            return {0, address.empty() ? "" : "inet " + address};
        if (command == "/system/bin/ip -4 route show table main default dev eth0")
            return {0, routes};
        return {0, {}};
    }
    std::string readFile(const std::string& path) override {
        auto found = files.find(path);
        return found == files.end() ? "" : found->second;
    }
    bool atomicFile(const std::string& path, const std::string& contents) override {
        ++writeAttempts;
        if (!writeResult) return false;
        files[path] = contents;
        return true;
    }
    void removeFile(const std::string& path) override { files.erase(path); }
    int64_t secondsNow() override { return now; }
    bool safe() override {
        ++safeCalls;
        if (safeCalls > safety.size()) return safety.back();
        return safety[safeCalls - 1];
    }
    std::string hookExecutable() override { return hook; }
    pid_t launchDhcp(const std::string&, const std::string&) override {
        ++launchCalls;
        return launchResult;
    }
    bool childExited(pid_t) override { return exited; }
    void stopChild(pid_t pid) override { stopped.push_back(pid); }
    bool updateDns(const std::string& names) override {
        ++dnsCalls;
        dns = names;
        return dnsResult;
    }

    bool ran(const std::string& command) const {
        return std::find(commands.begin(), commands.end(), command) != commands.end();
    }
    int count(const std::string& command) const {
        return static_cast<int>(std::count(commands.begin(), commands.end(), command));
    }
};

void startClient(FakeEffects& effects, WiredLease& lease, const Config& config,
                 const Observation& sample) {
    effects.launchResult = 41;
    CHECK(lease.tick(config, sample, effects) == "wired DHCP requested");
    effects.commands.clear();
    effects.safety = {true};
    effects.safeCalls = 0;
    effects.now = 101;
    effects.files[offerPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n1.1.1.1 8.8.8.8\n";
}
}

int main() {
    Config config;
    FakeEffects effects;
    effects.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    effects.address = "192.168.137.10/24";
    // The session becomes active after the address inventory, before address deletion.
    effects.safety = {true, true, false};

    WiredLease lease;
    CHECK(!lease.release(config, effects));
    CHECK(!effects.ran("/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
    CHECK(effects.files.count(ownedPath) == 1);
    CHECK(effects.safeCalls == 3);

    FakeEffects launchEffects;
    launchEffects.safety = {false};
    launchEffects.launchResult = 41;
    Observation sample;
    sample.carrier = true;
    sample.sessions = Sessions::Idle;
    WiredLease deferredLaunch;
    CHECK(deferredLaunch.tick(config, sample, launchEffects).empty());
    CHECK(launchEffects.launchCalls == 0);
    CHECK(launchEffects.safeCalls == 1);

    FakeEffects cadence;
    cadence.launchResult = 41;
    WiredLease client;
    CHECK(client.tick(config, sample, cadence) == "wired DHCP requested");
    CHECK(cadence.launchCalls == 1);
    cadence.exited = true;
    cadence.now = 114;
    CHECK(client.tick(config, sample, cadence).empty());
    CHECK(cadence.launchCalls == 1);
    cadence.exited = false;
    cadence.now = 115;
    CHECK(client.tick(config, sample, cadence) == "wired DHCP requested");
    CHECK(cadence.launchCalls == 2);

    sample.dhcp = true;
    FakeEffects androidDhcp;
    androidDhcp.routes = "default via 192.168.137.1 dev eth0";
    androidDhcp.launchResult = 41;
    WiredLease androidClient;
    CHECK(androidClient.tick(config, sample, androidDhcp).empty());
    CHECK(androidDhcp.launchCalls == 0);

    androidDhcp.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    androidDhcp.now = 115;
    CHECK(androidClient.tick(config, sample, androidDhcp) == "wired DHCP requested");
    CHECK(androidDhcp.launchCalls == 1);

    for (auto sessions : {Sessions::Active, Sessions::Unknown}) {
        FakeEffects blocked;
        blocked.launchResult = 41;
        sample.sessions = sessions;
        WiredLease blockedClient;
        CHECK(blockedClient.tick(config, sample, blocked).empty());
        CHECK(blocked.launchCalls == 0);
    }
    sample.sessions = Sessions::Idle;
    sample.dhcp = false;

    FakeEffects failedLaunch;
    WiredLease failedClient;
    CHECK(failedClient.tick(config, sample, failedLaunch) == "wired DHCP client launch failed");
    CHECK(failedLaunch.launchCalls == 1);

    FakeEffects missingHook;
    missingHook.hook.clear();
    WiredLease missingHookClient;
    CHECK(missingHookClient.tick(config, sample, missingHook) == "DHCP hook path unavailable");
    CHECK(missingHook.launchCalls == 0);

    FakeEffects addressEffects;
    WiredLease addressClient;
    startClient(addressEffects, addressClient, config, sample);
    addressEffects.safety = {true, false};
    CHECK(addressClient.tick(config, sample, addressEffects).empty());
    CHECK(!addressEffects.ran("/system/bin/ip addr add 192.168.137.10/24 dev eth0"));
    CHECK(addressEffects.files.count(ownedPath) == 0);
    CHECK(addressEffects.safeCalls == 2);

    FakeEffects routeEffects;
    WiredLease routeClient;
    startClient(routeEffects, routeClient, config, sample);
    routeEffects.address = "192.168.137.10/24";
    routeEffects.safety = {true, false};
    CHECK(routeClient.tick(config, sample, routeEffects).empty());
    CHECK(!routeEffects.ran("/system/bin/ip route add default via 192.168.137.1 dev eth0 src 192.168.137.10 proto 186 metric 42700"));
    CHECK(routeEffects.files.count(ownedPath) == 0);
    CHECK(routeEffects.safeCalls == 2);

    const std::string addressAdd = "/system/bin/ip addr add 192.168.137.10/24 dev eth0";
    const std::string routeAdd = "/system/bin/ip route add default via 192.168.137.1 dev eth0 src 192.168.137.10 proto 186 metric 42700";
    FakeEffects applyEffects;
    WiredLease applyClient;
    startClient(applyEffects, applyClient, config, sample);
    CHECK(applyClient.tick(config, sample, applyEffects) == "wired DHCP lease applied");
    CHECK(applyEffects.ran(addressAdd));
    CHECK(applyEffects.ran(routeAdd));
    CHECK(applyEffects.files[ownedPath] == "eth0\n192.168.137.10/24\n192.168.137.1\n\n");
    CHECK(applyEffects.dns == "1.1.1.1 8.8.8.8");

    applyEffects.address = "192.168.137.10/24";
    applyEffects.routes = "default via 192.168.137.1 dev eth0";
    applyEffects.now = 102;
    auto writes = applyEffects.writeAttempts;
    CHECK(applyClient.tick(config, sample, applyEffects).empty());
    CHECK(applyEffects.count(addressAdd) == 1);
    CHECK(applyEffects.count(routeAdd) == 1);
    CHECK(applyEffects.writeAttempts == writes);

    FakeEffects existingEffects;
    WiredLease existingClient;
    startClient(existingEffects, existingClient, config, sample);
    existingEffects.address = "192.168.137.10/24";
    existingEffects.routes = "default via 192.168.137.1 dev eth0";
    CHECK(existingClient.tick(config, sample, existingEffects) == "wired DHCP lease applied");
    CHECK(!existingEffects.ran(addressAdd));
    CHECK(!existingEffects.ran(routeAdd));
    CHECK(existingEffects.files[ownedPath] == "eth0\n\n\n\n");
    existingEffects.commands.clear();
    CHECK(existingClient.release(config, existingEffects));
    CHECK(existingEffects.commands.empty());
    CHECK(existingEffects.files.count(ownedPath) == 0);

    FakeEffects changedEffects;
    WiredLease changedClient;
    startClient(changedEffects, changedClient, config, sample);
    changedEffects.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    changedEffects.files[offerPath] = "eth0\n192.168.137.20/24\n192.168.137.2\n9.9.9.9\n";
    changedEffects.address = "192.168.137.10/24";
    changedEffects.routes = "default via 192.168.137.1 dev eth0";
    CHECK(changedClient.tick(config, sample, changedEffects) == "wired DHCP lease applied");
    CHECK(changedEffects.ran("/system/bin/ip route del default via 192.168.137.1 dev eth0 proto 186 metric 42700"));
    CHECK(changedEffects.ran("/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
    CHECK(changedEffects.ran("/system/bin/ip addr add 192.168.137.20/24 dev eth0"));
    CHECK(changedEffects.ran("/system/bin/ip route add default via 192.168.137.2 dev eth0 src 192.168.137.20 proto 186 metric 42700"));
    CHECK(changedEffects.files[ownedPath] == "eth0\n192.168.137.20/24\n192.168.137.2\n\n");
    CHECK(changedEffects.dns == "9.9.9.9");

    FakeEffects clearedEffects;
    WiredLease clearedClient;
    startClient(clearedEffects, clearedClient, config, sample);
    clearedEffects.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    clearedEffects.files[offerPath] = "eth0\n\n\n\n";
    clearedEffects.address = "192.168.137.10/24";
    clearedEffects.routes = "default via 192.168.137.1 dev eth0";
    CHECK(clearedClient.tick(config, sample, clearedEffects).empty());
    CHECK(clearedEffects.ran("/system/bin/ip addr del 192.168.137.10/24 dev eth0"));
    CHECK(clearedEffects.files.count(ownedPath) == 0);

    FakeEffects invalidEffects;
    WiredLease invalidClient;
    startClient(invalidEffects, invalidClient, config, sample);
    invalidEffects.files[offerPath] = "eth0\nnot-a-cidr\n192.168.137.1\n\n";
    CHECK(invalidClient.tick(config, sample, invalidEffects) == "invalid DHCP offer");
    CHECK(!invalidEffects.ran(addressAdd));
    CHECK(invalidEffects.files.count(ownedPath) == 0);

    for (auto sessions : {Sessions::Active, Sessions::Unknown}) {
        FakeEffects blockedApply;
        WiredLease blockedClient;
        startClient(blockedApply, blockedClient, config, sample);
        blockedApply.safety = {false};
        Observation activeSample = sample;
        activeSample.sessions = sessions;
        CHECK(blockedClient.tick(config, activeSample, blockedApply).empty());
        CHECK(!blockedApply.ran(addressAdd));
        CHECK(!blockedApply.ran(routeAdd));
        CHECK(blockedApply.files.count(ownedPath) == 0);

        blockedApply.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
        blockedApply.commands.clear();
        activeSample.carrier = false;
        CHECK(blockedClient.tick(config, activeSample, blockedApply).empty());
        CHECK(blockedApply.commands.empty());
        CHECK(blockedApply.stopped.empty());
        CHECK(blockedApply.files.count(ownedPath) == 1);
    }

    FakeEffects addressFailure;
    WiredLease addressFailureClient;
    startClient(addressFailure, addressFailureClient, config, sample);
    addressFailure.failedCommands = {addressAdd};
    CHECK(addressFailureClient.tick(config, sample, addressFailure) == "DHCP address failed");
    CHECK(addressFailure.files.count(ownedPath) == 0);
    CHECK(addressFailure.dnsCalls == 0);

    FakeEffects routeFailure;
    WiredLease routeFailureClient;
    startClient(routeFailure, routeFailureClient, config, sample);
    routeFailure.failedCommands = {routeAdd};
    CHECK(routeFailureClient.tick(config, sample, routeFailure) == "wired main route failed");
    CHECK(routeFailure.files[ownedPath] == "eth0\n192.168.137.10/24\n\n\n");
    CHECK(routeFailure.dnsCalls == 0);

    FakeEffects recordFailure;
    WiredLease recordFailureClient;
    startClient(recordFailure, recordFailureClient, config, sample);
    recordFailure.writeResult = false;
    CHECK(recordFailureClient.tick(config, sample, recordFailure) == "wired lease record write failed");
    CHECK(recordFailure.writeAttempts == 1);
    CHECK(recordFailure.files.count(ownedPath) == 0);
    CHECK(recordFailure.ran(addressAdd));
    CHECK(recordFailure.ran(routeAdd));

    FakeEffects dnsFailure;
    WiredLease dnsFailureClient;
    startClient(dnsFailure, dnsFailureClient, config, sample);
    dnsFailure.dnsResult = false;
    CHECK(dnsFailureClient.tick(config, sample, dnsFailure) == "Ubuntu DNS update failed");
    CHECK(dnsFailure.files[ownedPath] == "eth0\n192.168.137.10/24\n192.168.137.1\n\n");
    CHECK(dnsFailure.dnsCalls == 1);

    FakeEffects deleteFailure;
    WiredLease deleteFailureClient;
    startClient(deleteFailure, deleteFailureClient, config, sample);
    deleteFailure.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    deleteFailure.address = "192.168.137.10/24";
    deleteFailure.failedCommands = {"/system/bin/ip addr del 192.168.137.10/24 dev eth0"};
    CHECK(!deleteFailureClient.release(config, deleteFailure));
    CHECK(deleteFailure.files.count(ownedPath) == 1);
    CHECK(deleteFailure.stopped.size() == 1);

    FakeEffects releasedEffects;
    WiredLease releasedClient;
    startClient(releasedEffects, releasedClient, config, sample);
    releasedEffects.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    releasedEffects.address = "192.168.137.10/24";
    releasedEffects.routes = "default via 192.168.137.1 dev eth0";
    Observation noCarrier = sample;
    noCarrier.carrier = false;
    CHECK(releasedClient.tick(config, noCarrier, releasedEffects).empty());
    CHECK(releasedEffects.stopped.size() == 1);
    CHECK(releasedEffects.files.count(ownedPath) == 0);
    releasedEffects.commands.clear();
    CHECK(releasedClient.tick(config, noCarrier, releasedEffects).empty());
    CHECK(releasedEffects.commands.empty());
    CHECK(releasedEffects.stopped.size() == 1);

    FakeEffects unsafeRelease;
    unsafeRelease.safety = {false};
    unsafeRelease.files[ownedPath] = "eth0\n192.168.137.10/24\n192.168.137.1\n\n";
    unsafeRelease.files[offerPath] = "eth0\n\n\n\n";
    WiredLease unsafeClient;
    CHECK(!unsafeClient.release(config, unsafeRelease));
    CHECK(unsafeRelease.commands.empty());
    CHECK(unsafeRelease.files.count(ownedPath) == 1);
    CHECK(unsafeRelease.files.count(offerPath) == 1);

    FakeEffects otherInterface;
    otherInterface.files[ownedPath] = "wlan0\n192.168.137.10/24\n192.168.137.1\n\n";
    WiredLease otherInterfaceClient;
    CHECK(!otherInterfaceClient.release(config, otherInterface));
    CHECK(otherInterface.commands.empty());
    CHECK(otherInterface.files.count(ownedPath) == 1);
}
