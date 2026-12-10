#include <fcntl.h>
#include <linux/netlink.h>
#include <linux/rtnetlink.h>
#include <poll.h>
#include <sys/file.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <unistd.h>

#include <cstdio>
#include <string>

#include "configuration_coordinator.hpp"
#include "dhcp_hook.hpp"
#include "platform.hpp"
#include "resources.hpp"
#include "status_reporting.hpp"

namespace {
std::string StatePath(const char* name) {
  return std::string(kStateDirectory) + name;
}

UniqueFd OpenEventSocket() {
  UniqueFd events(socket(AF_NETLINK, SOCK_RAW | SOCK_CLOEXEC | SOCK_NONBLOCK,
                         NETLINK_ROUTE));
  if (!events.IsValid()) return events;
  sockaddr_nl address{};
  address.nl_family = AF_NETLINK;
  address.nl_groups = RTMGRP_LINK | RTMGRP_IPV4_IFADDR | RTMGRP_IPV4_ROUTE;
  if (bind(events.Get(), reinterpret_cast<sockaddr*>(&address),
           sizeof(address)) < 0) {
    return UniqueFd{};
  }
  return events;
}

void WaitNext(int events) {
  pollfd descriptor{events, POLLIN, 0};
  if (poll(&descriptor, 1, 5000) > 0) {
    char data[8192];
    for (int index = 0;
         index < 32 && recv(events, data, sizeof(data), MSG_DONTWAIT) > 0;
         ++index) {
    }
    poll(nullptr, 0, 500);
  }
}
}  // namespace

/**
 * @brief 启动观察模式、常驻网络恢复循环，或处理 udhcpc 回调。
 * @details --observe 只采样一次；--run 持续应用配置并恢复网络。
 *          udhcpc 以事件名调用同一可执行文件，进入独立的 hook 分支。
 */
int main(int argc, char** argv) {
  if (argc == 2 && argv[1][0] != '-') return RunDhcpHook(argv[1]);
  if (argc != 2 || (std::string(argv[1]) != "--run" &&
                    std::string(argv[1]) != "--observe")) {
    fputs("usage: field-networkd --observe | --run\n", stderr);
    return 2;
  }

  // 在入口组装真实系统能力；测试可以向工作流注入替身。
  ProcessCommandRunner commands;
  PosixStateStorage storage;
  MonotonicClock clock;
  AndroidSshOperations ssh_operations(commands, storage);
  AndroidWiredEffects wired_effects(commands, storage, clock, ssh_operations);
  WiredRecovery wired(wired_effects);
  AndroidWirelessOperations wireless_operations(commands, storage,
                                                ssh_operations);
  WirelessRecovery wireless(wireless_operations, clock, storage);
  SshSupervisor ssh(ssh_operations);
  NetworkObserver observer(commands, storage, clock);
  ConfigurationCoordinator configuration(storage, ssh_operations, wired,
                                         wireless);

  std::string desired = storage.ReadFile(StatePath("config.json"));
  if (std::string(argv[1]) == "--observe") {
    Config config;
    bool valid = ParseConfig(desired, config);
    SshObservation ssh_observation = ssh.Observe();
    Observation observation = observer.Observe(config, ssh_observation);
    std::string report = FormatStatus(
        observation,
        observation.hotspot_active ? Mode::kHotspot : Mode::kWaiting, 0,
        valid ? "observation" : "observing default interfaces");
    fputs(report.c_str(), stdout);
    return 0;
  }

  // 单实例锁保护共享状态与网络资源；Netlink 事件用于提前唤醒循环。
  UniqueFd lock(open(StatePath("daemon.lock").c_str(),
                     O_CLOEXEC | O_NOFOLLOW | O_CREAT | O_RDWR, 0600));
  if (!lock.IsValid() || flock(lock.Get(), LOCK_EX | LOCK_NB) < 0) return 1;
  UniqueFd events = OpenEventSocket();
  configuration.Restore(storage.ReadFile(StatePath("applied.json")));
  std::string boot_id = storage.ReadFile("/proc/sys/kernel/random/boot_id");
  std::string reason = "started";
  if (configuration.IsConfigured() && !boot_id.empty() &&
      storage.ReadFile(StatePath("healthy.boot")) ==
          boot_id + std::to_string(configuration.GetConfig().revision)) {
    wireless.RestoreHealthy();
  }

  std::string last_status;
  // 每轮先观察和应用配置，再恢复服务，最后发布状态并等待下一次采样。
  for (;;) {
    desired = storage.ReadFile(StatePath("config.json"));
    SshObservation ssh_observation = ssh.Observe();
    Observation observation =
        observer.Observe(configuration.GetConfig(), ssh_observation);
    ConfigurationUpdate update =
        configuration.ApplyDesired(desired, observation);
    if (!update.reason.empty()) reason = update.reason;
    // 配置生效可能改变接口或服务；后续恢复应使用新配置重新采样。
    if (update.applied) {
      ssh_observation = ssh.Observe();
      observation =
          observer.Observe(configuration.GetConfig(), ssh_observation);
    }

    int64_t now = clock.SecondsNow();
    std::string note =
        ssh.Recover(configuration.IsConfigured(), now, ssh_observation);
    if (!note.empty()) reason = note;
    if (configuration.IsConfigured()) {
      note = wired.Recover(configuration.GetConfig(), observation, now);
      if (!note.empty()) reason = note;
      note = wireless.Recover(configuration.GetConfig(), observation, now);
      if (!note.empty()) reason = note;

      std::string marker =
          boot_id + std::to_string(configuration.GetConfig().revision);
      if (!boot_id.empty() && wireless.GetMode() == Mode::kHealthy &&
          storage.ReadFile(StatePath("healthy.boot")) != marker) {
        storage.WriteAtomically(StatePath("healthy.boot"), marker);
      }
      if (wireless.GetMode() != Mode::kHealthy) {
        storage.RemoveFile(StatePath("healthy.boot"));
      }
    }

    std::string report = FormatStatus(
        observation, wireless.GetMode(),
        configuration.IsConfigured() ? configuration.GetConfig().revision : 0,
        reason);
    if (report != last_status &&
        storage.WriteAtomically(StatePath("status.json"), report)) {
      last_status = report;
    }
    WaitNext(events.Get());
  }
}
