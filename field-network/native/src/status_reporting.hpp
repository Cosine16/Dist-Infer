#pragma once

#include <string>

#include "observation.hpp"

std::string FormatStatus(const Observation& observation, Mode mode,
                         int applied_revision, const std::string& reason);
