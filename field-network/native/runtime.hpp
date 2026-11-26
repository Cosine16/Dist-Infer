#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "process.hpp"

class Clock {
 public:
  virtual ~Clock() = default;
  virtual int64_t SecondsNow() = 0;
};

class CommandRunner {
 public:
  virtual ~CommandRunner() = default;
  virtual CommandResult Run(const std::vector<std::string>& arguments,
                            unsigned timeout_ms = 3000) = 0;
};

class StateStorage {
 public:
  virtual ~StateStorage() = default;
  virtual std::string ReadFile(const std::string& path,
                               size_t limit = 8192) = 0;
  virtual bool WriteAtomically(const std::string& path,
                               const std::string& contents) = 0;
  virtual void RemoveFile(const std::string& path) = 0;
};

class MonotonicClock final : public Clock {
 public:
  int64_t SecondsNow() override;
};

class ProcessCommandRunner final : public CommandRunner {
 public:
  CommandResult Run(const std::vector<std::string>& arguments,
                    unsigned timeout_ms = 3000) override;
};

class PosixStateStorage final : public StateStorage {
 public:
  std::string ReadFile(const std::string& path, size_t limit = 8192) override;
  bool WriteAtomically(const std::string& path,
                       const std::string& contents) override;
  void RemoveFile(const std::string& path) override;
};
