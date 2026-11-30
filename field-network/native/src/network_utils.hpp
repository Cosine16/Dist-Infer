#pragma once

#include <cstdint>
#include <string>
#include <vector>

#include "policy.hpp"
#include "process.hpp"

std::string Ipv4String(uint32_t address);
std::vector<std::string> SplitWords(const std::string& text);
bool CommandSucceeded(const CommandResult& result);
bool DefaultRouteOn(const CommandResult& routes, const std::string& interface);
bool SubnetAvailable(const Prefix& candidate, const CommandResult& routes,
                     const std::string& ignored_interface = "");
