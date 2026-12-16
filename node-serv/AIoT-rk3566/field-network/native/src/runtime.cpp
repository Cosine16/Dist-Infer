#include "runtime.hpp"

#include <unistd.h>

#include <chrono>
#include <fstream>

#include "resources.hpp"

int64_t MonotonicClock::SecondsNow() {
  return std::chrono::duration_cast<std::chrono::seconds>(
             std::chrono::steady_clock::now().time_since_epoch())
      .count();
}

CommandResult ProcessCommandRunner::Run(
    const std::vector<std::string>& arguments, unsigned timeout_ms) {
  return RunCommand(arguments, timeout_ms);
}

std::string PosixStateStorage::ReadFile(const std::string& path, size_t limit) {
  std::ifstream input(path, std::ios::binary);
  std::string contents(limit + 1, '\0');
  if (!input) return {};
  input.read(contents.data(), contents.size());
  std::streamsize count = input.gcount();
  if (static_cast<size_t>(count) > limit || input.bad()) return {};
  contents.resize(count);
  return contents;
}

bool PosixStateStorage::WriteAtomically(const std::string& path,
                                        const std::string& contents) {
  TemporaryFile temporary =
      TemporaryFile::Create(path + ".tmp", 0600, TemporaryFileMode::kReplace);
  return temporary.IsValid() && temporary.WriteAndSync(contents) &&
         temporary.Commit(path);
}

void PosixStateStorage::RemoveFile(const std::string& path) {
  unlink(path.c_str());
}
