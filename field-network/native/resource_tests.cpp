#include <fcntl.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <unistd.h>

#include <cerrno>
#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <string>
#include <utility>

#include "process.hpp"
#include "resources.hpp"
#include "runtime.hpp"

#define CHECK(expression)                                           \
  do {                                                              \
    if (!(expression)) {                                            \
      std::fprintf(stderr, "line %d: %s\n", __LINE__, #expression); \
      std::exit(1);                                                 \
    }                                                               \
  } while (false)

namespace {
std::string ReadText(const std::string& path) {
  std::ifstream input(path);
  return std::string(std::istreambuf_iterator<char>(input),
                     std::istreambuf_iterator<char>());
}

void TestDescriptors() {
  int descriptors[2];
  CHECK(pipe(descriptors) == 0);
  UniqueFd reader(descriptors[0]);
  UniqueFd writer(descriptors[1]);
  UniqueFd moved(std::move(writer));
  CHECK(!writer.IsValid());
  CHECK(moved.Get() == descriptors[1]);
  writer = std::move(moved);
  CHECK(!moved.IsValid());
  CHECK(write(writer.Get(), "x", 1) == 1);
  char value = 0;
  CHECK(read(reader.Get(), &value, 1) == 1 && value == 'x');
  int old_reader = reader.Release();
  CHECK(!reader.IsValid());
  CHECK(close(old_reader) == 0);

  UniqueFd replaced(open("/dev/null", O_RDONLY));
  int closed_by_move = replaced.Get();
  replaced = UniqueFd(open("/dev/null", O_RDONLY));
  errno = 0;
  CHECK(fcntl(closed_by_move, F_GETFD) == -1 && errno == EBADF);
}

void TestTemporaryFiles(const std::string& directory) {
  PosixStateStorage storage;
  std::string destination = directory + "/state.json";
  CHECK(storage.WriteAtomically(destination, "first"));
  CHECK(ReadText(destination) == "first");
  CHECK(storage.WriteAtomically(destination, "second"));
  CHECK(ReadText(destination) == "second");
  CHECK(access((destination + ".tmp").c_str(), F_OK) != 0);

  std::string exclusive = directory + "/exclusive";
  CHECK(storage.WriteAtomically(exclusive, "keep"));
  {
    TemporaryFile temporary =
        TemporaryFile::Create(exclusive, 0600, TemporaryFileMode::kExclusive);
    CHECK(!temporary.IsValid());
  }
  CHECK(ReadText(exclusive) == "keep");

  std::string blocked = directory + "/blocked";
  CHECK(mkdir(blocked.c_str(), 0700) == 0);
  CHECK(!storage.WriteAtomically(blocked, "contents"));
  CHECK(access((blocked + ".tmp").c_str(), F_OK) != 0);
  CHECK(rmdir(blocked.c_str()) == 0);

  std::string first_path = directory + "/first.tmp";
  std::string second_path = directory + "/second.tmp";
  std::string moved_destination = directory + "/moved-state";
  TemporaryFile first =
      TemporaryFile::Create(first_path, 0600, TemporaryFileMode::kExclusive);
  {
    TemporaryFile second =
        TemporaryFile::Create(second_path, 0600, TemporaryFileMode::kExclusive);
    CHECK(first.IsValid() && second.IsValid());
    first = std::move(second);
    CHECK(!second.IsValid());
    CHECK(access(first_path.c_str(), F_OK) != 0);
    CHECK(access(second_path.c_str(), F_OK) == 0);
    first = std::move(first);
    CHECK(first.IsValid());
    CHECK(access(second_path.c_str(), F_OK) == 0);
  }
  // Destroying the source does not remove the transferred path.
  CHECK(access(second_path.c_str(), F_OK) == 0);
  CHECK(first.WriteAndSync("moved"));
  CHECK(first.Commit(moved_destination));
  CHECK(ReadText(moved_destination) == "moved");
  CHECK(access(second_path.c_str(), F_OK) != 0);

  std::string failed_path = directory + "/failed-commit.tmp";
  std::string blocked_commit = directory + "/blocked-commit";
  CHECK(mkdir(blocked_commit.c_str(), 0700) == 0);
  {
    TemporaryFile failed =
        TemporaryFile::Create(failed_path, 0600, TemporaryFileMode::kExclusive);
    CHECK(failed.WriteAndSync("contents"));
    CHECK(!failed.Commit(blocked_commit));
    CHECK(access(failed_path.c_str(), F_OK) == 0);
  }
  CHECK(access(failed_path.c_str(), F_OK) != 0);
  CHECK(rmdir(blocked_commit.c_str()) == 0);
}

void TestChildren() {
  pid_t pid = fork();
  CHECK(pid >= 0);
  if (pid == 0) _exit(7);
  ChildProcess child(pid);
  ChildProcess moved(std::move(child));
  CHECK(!child.IsOwned());
  CHECK(moved.Wait());
  CHECK(moved.ExitCode() == 7);
  CHECK(!moved.IsOwned());

  pid = fork();
  CHECK(pid >= 0);
  if (pid == 0) {
    for (;;) pause();
  }
  ChildProcess stopped(pid);
  CHECK(stopped.Poll() == ChildState::kRunning);
  CHECK(stopped.Stop());
  CHECK(!stopped.IsOwned());
  CHECK(stopped.ExitCode() == -1);

  pid = fork();
  CHECK(pid >= 0);
  if (pid == 0) _exit(11);
  ChildProcess completed(pid);
  pid = fork();
  CHECK(pid >= 0);
  if (pid == 0) {
    for (;;) pause();
  }
  ChildProcess reassigned(pid);
  reassigned = std::move(completed);
  CHECK(reassigned.Wait());
  CHECK(reassigned.ExitCode() == 11);
  CHECK(!completed.IsOwned());
}

void TestCommands() {
  CommandResult result = RunCommand(
      {"/bin/sh", "-c", "printf stdout; printf stderr >&2; exit 3"}, 3000);
  CHECK(result.code == 3);
  CHECK(result.output.find("stdout") != std::string::npos);
  CHECK(result.output.find("stderr") != std::string::npos);

  auto started = std::chrono::steady_clock::now();
  result = RunCommand({"/bin/sh", "-c", "sleep 30"}, 50);
  auto elapsed = std::chrono::steady_clock::now() - started;
  CHECK(result.code == -1);
  CHECK(elapsed < std::chrono::seconds(5));

  result = RunCommand(
      {"/bin/sh", "-c", "while :; do printf '0123456789abcdef'; done"}, 5000);
  CHECK(result.code == -1);
  CHECK(result.output.size() <= 524288);

  result = RunCommand({"/definitely/not/a/program"}, 1000);
  CHECK(result.code == 127);
}
}  // namespace

int main() {
  char path[] = "/tmp/field-network-resource-test-XXXXXX";
  CHECK(mkdtemp(path) != nullptr);
  std::string directory(path);
  TestDescriptors();
  TestTemporaryFiles(directory);
  TestChildren();
  TestCommands();
  unlink((directory + "/state.json").c_str());
  unlink((directory + "/exclusive").c_str());
  unlink((directory + "/moved-state").c_str());
  CHECK(rmdir(directory.c_str()) == 0);
}
