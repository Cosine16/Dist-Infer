#pragma once

#include <string>

#include "observation.hpp"

/** @brief 将当前采样、策略阶段、已应用版本与诊断序列化为状态。 */
std::string FormatStatus(const Observation& observation, Mode mode,
                         int applied_revision, const std::string& reason);
