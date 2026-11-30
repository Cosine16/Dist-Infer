#include "network_utils.hpp"

#include <arpa/inet.h>

#include <sstream>

std::string Ipv4String(uint32_t address) {
  in_addr raw{htonl(address)};
  char text[INET_ADDRSTRLEN];
  return inet_ntop(AF_INET, &raw, text, sizeof(text)) ? text : "";
}

std::vector<std::string> SplitWords(const std::string& text) {
  std::istringstream input(text);
  std::vector<std::string> words;
  std::string word;
  while (input >> word) words.push_back(word);
  return words;
}

bool CommandSucceeded(const CommandResult& result) {
  return result.code == 0 && result.output.find("Error") == std::string::npos &&
         result.output.find("Exception") == std::string::npos &&
         result.output.find("failed") == std::string::npos &&
         result.output.find("Unknown command") == std::string::npos;
}

bool DefaultRouteOn(const CommandResult& routes, const std::string& interface) {
  std::istringstream input(routes.output);
  std::string line;
  while (std::getline(input, line)) {
    std::vector<std::string> words = SplitWords(line);
    if (words.empty() || words.front() != "default") continue;
    for (size_t index = 1; index < words.size(); ++index) {
      if (words[index - 1] == "dev" && words[index] == interface) return true;
    }
  }
  return false;
}

bool SubnetAvailable(const Prefix& candidate, const CommandResult& routes,
                     const std::string& ignored_interface) {
  if (!CommandSucceeded(routes)) return false;
  std::istringstream input(routes.output);
  std::string line;
  while (std::getline(input, line)) {
    std::vector<std::string> words = SplitWords(line);
    bool ignored = false;
    for (size_t index = 1; index < words.size(); ++index) {
      if (words[index - 1] == "dev" && words[index] == ignored_interface) {
        ignored = true;
      }
    }
    if (ignored || words.empty()) continue;
    size_t first = 0;
    if (words[0] == "local" || words[0] == "broadcast" ||
        words[0] == "unreachable" || words[0] == "prohibit" ||
        words[0] == "blackhole" || words[0] == "throw" ||
        words[0] == "unicast" || words[0] == "anycast") {
      ++first;
    }
    if (first == words.size() || words[first] == "default") continue;
    std::string cidr = words[first];
    if (cidr.find('/') == std::string::npos) cidr += "/32";
    Prefix other;
    if (!ParsePrefix(cidr, other) || candidate.Overlaps(other)) return false;
  }
  return true;
}
