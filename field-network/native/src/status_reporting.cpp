#include "status_reporting.hpp"

#include <sstream>

namespace {
std::string QuoteJson(const std::string& text) {
  std::string output = "\"";
  for (unsigned char character : text) {
    if (character == '"' || character == '\\') output += '\\';
    if (character >= 32 && character < 127)
      output += static_cast<char>(character);
  }
  return output + "\"";
}

const char* ModeName(Mode mode) {
  switch (mode) {
    case Mode::kHotspot:
      return "hotspot";
    case Mode::kRetrying:
      return "retrying";
    case Mode::kHealthy:
      return "healthy";
    default:
      return "waiting";
  }
}
}  // namespace

std::string FormatStatus(const Observation& observation, Mode mode,
                         int applied_revision, const std::string& reason) {
  std::ostringstream output;
  output << std::boolalpha << "{\"ethernetCarrier\":" << observation.carrier
         << ",\"ethernetAddress\":" << QuoteJson(observation.ethernet_address)
         << ",\"wifiAddress\":" << QuoteJson(observation.wifi_address)
         << ",\"wifiFrequencyMHz\":" << observation.frequency_mhz
         << ",\"hotspotActive\":" << observation.hotspot_active
         << ",\"hotspotAddress\":" << QuoteJson(observation.hotspot_address)
         << ",\"sshListening\":" << observation.ssh_listening
         << ",\"sessionState\":"
         << QuoteJson(observation.sessions == Sessions::kUnknown ? "unknown"
                      : observation.sessions == Sessions::kIdle  ? "idle"
                                                                 : "active")
         << ",\"sessionLocalAddresses\":"
         << QuoteJson(observation.session_addresses)
         << ",\"tailnetState\":" << QuoteJson(observation.tailnet_state)
         << ",\"androidInternetValidation\":"
         << QuoteJson(observation.internet_validation)
         << ",\"mode\":" << QuoteJson(ModeName(mode))
         << ",\"ready\":" << observation.ready
         << ",\"appliedRevision\":" << applied_revision
         << ",\"reason\":" << QuoteJson(reason) << "}\n";
  return output.str();
}
