#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "observation.hpp"
#include "process.hpp"

class WiredLeaseEffects {
 public:
  virtual ~WiredLeaseEffects() = default;
  virtual CommandResult Run(const std::vector<std::string>& arguments,
                            unsigned timeout_ms = 3000) = 0;
  virtual std::string ReadFile(const std::string& path) = 0;
  virtual bool WriteAtomically(const std::string& path,
                               const std::string& contents) = 0;
  virtual void RemoveFile(const std::string& path) = 0;
  virtual int64_t SecondsNow() = 0;
  virtual bool SessionsIdle() = 0;
  virtual std::string HookExecutable() = 0;
  virtual bool HasDhcpClient() = 0;
  virtual bool LaunchDhcp(const std::string& interface,
                          const std::string& executable) = 0;
  virtual bool DhcpClientExited() = 0;
  virtual bool StopDhcpClient() = 0;
  virtual bool UpdateDns(const std::string& nameservers) = 0;
  virtual bool EthernetInterfaceExists(const std::string& interface) = 0;
  virtual std::vector<std::string> InterfaceAddresses(
      const std::string& interface) = 0;
};

class WiredLease {
 public:
  std::string Tick(const Config& config, const Observation& sample,
                   WiredLeaseEffects& effects);
  bool Release(const Config& config, WiredLeaseEffects& effects);

 private:
  bool Clean(const Config& config, WiredLeaseEffects& effects);

  int64_t last_start_seconds_ = -30;
};
