#include <algorithm>
#include <cctype>
#include <charconv>
#include <map>

#include "policy.hpp"

namespace {
bool ParseUnsigned(const std::string& text, unsigned& number) {
  char const* end = text.data() + text.size();
  auto result = std::from_chars(text.data(), end, number);
  return result.ec == std::errc{} && result.ptr == end && !text.empty();
}

struct Value {
  std::string text;
  bool quoted;
};

struct Reader {
  const std::string& text;
  size_t position = 0;

  void SkipWhitespace() {
    while (position < text.size() &&
           std::isspace(static_cast<unsigned char>(text[position]))) {
      ++position;
    }
  }

  bool Take(char expected) {
    SkipWhitespace();
    if (position == text.size() || text[position] != expected) return false;
    ++position;
    return true;
  }

  bool ReadQuoted(std::string& output) {
    if (!Take('"')) return false;
    while (position < text.size() && text[position] != '"') {
      char value = text[position++];
      if (value == '\\' && position < text.size() && text[position] == '/') {
        value = text[position++];
      }
      if (value < 32 || value > 126 || value == '\\') return false;
      output.push_back(value);
    }
    return Take('"');
  }

  bool ReadObject(std::map<std::string, Value>& fields) {
    if (!Take('{')) return false;
    do {
      std::string key;
      Value value{};
      if (!ReadQuoted(key) || !Take(':')) return false;
      SkipWhitespace();
      if (position < text.size() && text[position] == '"') {
        value.quoted = true;
        if (!ReadQuoted(value.text)) return false;
      } else {
        while (position < text.size() && text[position] >= '0' &&
               text[position] <= '9') {
          value.text += text[position++];
        }
        if (value.text.empty() ||
            (value.text.size() > 1 && value.text[0] == '0')) {
          return false;
        }
      }
      if (!fields.emplace(key, value).second) return false;
    } while (Take(','));
    if (!Take('}')) return false;
    SkipWhitespace();
    return position == text.size();
  }
};

}  // namespace

bool ParsePrefix(const std::string& text, Prefix& output) {
  size_t position = 0;
  uint32_t address = 0;
  for (int octet = 0; octet < 4; ++octet) {
    size_t end =
        octet == 3 ? text.find('/', position) : text.find('.', position);
    if (end == std::string::npos) return false;
    unsigned number = 0;
    std::string part = text.substr(position, end - position);
    if (!ParseUnsigned(part, number) || number > 255 ||
        (part.size() > 1 && part[0] == '0')) {
      return false;
    }
    address = address * 256 + number;
    position = end + 1;
  }
  unsigned bits = 0;
  if (!ParseUnsigned(text.substr(position), bits) || bits > 32) return false;
  output = {address, bits ? UINT32_MAX << (32 - bits) : 0u, bits};
  return true;
}

bool ParseHostPrefix(const std::string& text, Prefix& prefix) {
  if (!ParsePrefix(text, prefix) || prefix.bits < 16 || prefix.bits > 30) {
    return false;
  }
  bool private_address = (prefix.ip >> 24) == 10 ||
                         (prefix.ip >> 20) == 0xac1 ||
                         (prefix.ip >> 16) == 0xc0a8;
  return private_address && (prefix.ip & ~prefix.mask) != 0 &&
         (prefix.ip | prefix.mask) != UINT32_MAX;
}

bool ParseConfig(const std::string& json, Config& output) {
  Config config;
  std::map<std::string, Value> fields;
  if (json.size() > 8192 || !Reader{json}.ReadObject(fields) ||
      fields.size() != 11) {
    return false;
  }
  auto integer = [&](const char* key, int minimum, int maximum,
                     int& destination) {
    auto found = fields.find(key);
    unsigned number = 0;
    if (found == fields.end() || found->second.quoted ||
        !ParseUnsigned(found->second.text, number) ||
        number < static_cast<unsigned>(minimum) ||
        number > static_cast<unsigned>(maximum)) {
      return false;
    }
    destination = static_cast<int>(number);
    return true;
  };
  auto string = [&](const char* key, std::string& destination) {
    auto found = fields.find(key);
    if (found == fields.end() || !found->second.quoted) return false;
    destination = found->second.text;
    return true;
  };
  int version = 0;
  if (!integer("version", 1, 1, version) ||
      !integer("revision", 1, 2147483647, config.revision) ||
      !integer("dhcpWaitSeconds", 5, 600, config.dhcp_wait_seconds) ||
      !integer("hotspotIdleSeconds", 30, 86400, config.hotspot_idle_seconds) ||
      !integer("staRetrySeconds", 5, 300, config.sta_retry_seconds) ||
      !integer("linkFailureSeconds", 5, 600, config.link_failure_seconds) ||
      !string("ethernetInterface", config.ethernet_interface) ||
      !string("wifiInterface", config.wifi_interface) ||
      !string("fallbackCidr", config.fallback_cidr) ||
      !string("hotspotCidr", config.hotspot_cidr) ||
      !string("hotspotSsid", config.hotspot_ssid)) {
    return false;
  }
  auto valid_name = [](const std::string& value, bool ssid) {
    return !value.empty() && value.size() <= (ssid ? 32u : 15u) &&
           std::all_of(value.begin(), value.end(),
                       [&](unsigned char character) {
                         return std::isalnum(character) || character == '_' ||
                                character == '-' || character == '.' ||
                                (ssid && character == ' ');
                       });
  };
  Prefix fallback;
  Prefix hotspot;
  if (!valid_name(config.ethernet_interface, false) ||
      !valid_name(config.wifi_interface, false) ||
      config.ethernet_interface == config.wifi_interface ||
      !valid_name(config.hotspot_ssid, true) ||
      !std::isalpha(static_cast<unsigned char>(config.ethernet_interface[0])) ||
      !std::isalpha(static_cast<unsigned char>(config.wifi_interface[0])) ||
      config.ethernet_interface == "lo" || config.wifi_interface == "lo" ||
      config.hotspot_ssid.find_first_not_of(' ') == std::string::npos ||
      !ParseHostPrefix(config.fallback_cidr, fallback) ||
      !ParseHostPrefix(config.hotspot_cidr, hotspot) ||
      fallback.Overlaps(hotspot)) {
    return false;
  }
  output = config;
  return true;
}
