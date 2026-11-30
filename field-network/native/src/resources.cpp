#include "resources.hpp"

#include <fcntl.h>
#include <unistd.h>

#include <cerrno>
#include <utility>

UniqueFd::~UniqueFd() noexcept { Reset(); }

UniqueFd::UniqueFd(UniqueFd&& other) noexcept : descriptor_(other.Release()) {}

UniqueFd& UniqueFd::operator=(UniqueFd&& other) noexcept {
  if (this != &other) {
    Reset();
    descriptor_ = other.Release();
  }
  return *this;
}

int UniqueFd::Release() noexcept {
  int descriptor = descriptor_;
  descriptor_ = -1;
  return descriptor;
}

void UniqueFd::Reset(int descriptor) noexcept {
  if (descriptor_ >= 0) {
    // Linux and Android may reuse a descriptor after an interrupted close.
    close(descriptor_);
  }
  descriptor_ = descriptor;
}

TemporaryFile::TemporaryFile(TemporaryFile&& other) noexcept
    : path_(std::move(other.path_)),
      descriptor_(std::move(other.descriptor_)),
      remove_on_destruction_(other.remove_on_destruction_) {
  other.remove_on_destruction_ = false;
  other.path_.clear();
}

TemporaryFile& TemporaryFile::operator=(TemporaryFile&& other) noexcept {
  if (this == &other) return *this;
  CleanUp();
  path_ = std::move(other.path_);
  descriptor_ = std::move(other.descriptor_);
  remove_on_destruction_ = other.remove_on_destruction_;
  other.remove_on_destruction_ = false;
  other.path_.clear();
  return *this;
}

TemporaryFile::~TemporaryFile() noexcept { CleanUp(); }

void TemporaryFile::CleanUp() noexcept {
  descriptor_.Reset();
  if (remove_on_destruction_) unlink(path_.c_str());
  remove_on_destruction_ = false;
}

TemporaryFile TemporaryFile::Create(const std::string& path, mode_t mode,
                                    TemporaryFileMode creation_mode) noexcept {
  int flags = O_CREAT | O_WRONLY | O_CLOEXEC;
  if (creation_mode == TemporaryFileMode::kReplace) {
    flags |= O_TRUNC | O_NOFOLLOW;
  } else {
    flags |= O_EXCL;
  }
  int descriptor = open(path.c_str(), flags, mode);
  if (descriptor < 0) return {};

  TemporaryFile temporary;
  temporary.descriptor_.Reset(descriptor);
  try {
    temporary.path_ = path;
  } catch (...) {
    temporary.descriptor_.Reset();
    unlink(path.c_str());
    return {};
  }
  temporary.remove_on_destruction_ = true;
  return temporary;
}

bool TemporaryFile::WriteAndSync(const std::string& contents) noexcept {
  if (!descriptor_.IsValid()) return false;
  ssize_t written = write(descriptor_.Get(), contents.data(), contents.size());
  return written == static_cast<ssize_t>(contents.size()) &&
         fsync(descriptor_.Get()) == 0;
}

bool TemporaryFile::Commit(const std::string& destination) noexcept {
  if (!descriptor_.IsValid()) return false;
  descriptor_.Reset();
  if (rename(path_.c_str(), destination.c_str()) != 0) return false;
  remove_on_destruction_ = false;
  path_.clear();
  return true;
}
