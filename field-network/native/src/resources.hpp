#pragma once

#include <sys/types.h>

#include <string>

/** @brief 独占文件描述符，在析构或重置时关闭；支持转移所有权。 */
class UniqueFd {
 public:
  UniqueFd() noexcept = default;
  explicit UniqueFd(int descriptor) noexcept : descriptor_(descriptor) {}
  ~UniqueFd() noexcept;

  UniqueFd(const UniqueFd&) = delete;
  UniqueFd& operator=(const UniqueFd&) = delete;
  UniqueFd(UniqueFd&& other) noexcept;
  UniqueFd& operator=(UniqueFd&& other) noexcept;

  int Get() const noexcept { return descriptor_; }
  bool IsValid() const noexcept { return descriptor_ >= 0; }
  int Release() noexcept;
  void Reset(int descriptor = -1) noexcept;

 private:
  int descriptor_ = -1;
};

enum class TemporaryFileMode { kReplace, kExclusive };

/** @brief 管理临时文件，未提交时负责清理，用于安全发布文件内容。 */
class TemporaryFile {
 public:
  TemporaryFile() noexcept = default;
  ~TemporaryFile() noexcept;

  TemporaryFile(const TemporaryFile&) = delete;
  TemporaryFile& operator=(const TemporaryFile&) = delete;
  TemporaryFile(TemporaryFile&& other) noexcept;
  TemporaryFile& operator=(TemporaryFile&& other) noexcept;

  static TemporaryFile Create(const std::string& path, mode_t mode,
                              TemporaryFileMode creation_mode) noexcept;

  bool IsValid() const noexcept { return descriptor_.IsValid(); }
  /** @brief 写入内容并同步临时文件。 */
  bool WriteAndSync(const std::string& contents) noexcept;
  /** @brief 将临时文件提交到目标路径。 */
  bool Commit(const std::string& destination) noexcept;

 private:
  void CleanUp() noexcept;

  std::string path_;
  UniqueFd descriptor_;
  bool remove_on_destruction_ = false;
};
