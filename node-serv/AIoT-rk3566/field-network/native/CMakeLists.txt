cmake_minimum_required(VERSION 3.22)

project(field_network LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_EXPORT_COMPILE_COMMANDS ON CACHE BOOL "Export compiler commands for clangd")

include(cmake/FieldNetworkOptions.cmake)

add_library(policy STATIC
        src/policy.cpp
        src/config.cpp
)

add_library(lease-core STATIC
        src/lease_data.cpp
        src/dhcp_hook.cpp
)

add_library(runtime-core STATIC
        src/resources.cpp
        src/process.cpp
        src/runtime.cpp
        src/network_utils.cpp
)
add_library(workflows STATIC
  src/lease.cpp
  src/wired_recovery.cpp
  src/wireless_recovery.cpp
  src/ssh_supervisor.cpp
  src/configuration_coordinator.cpp
  src/status_reporting.cpp
)

target_link_libraries(workflows PUBLIC policy lease-core runtime-core)

foreach(target policy lease-core runtime-core workflows)
  target_include_directories(${target} PUBLIC src)
  target_link_libraries(${target} PRIVATE field-network-options)
endforeach()

if(ANDROID)
  add_executable(field-networkd src/main.cpp src/platform.cpp src/lease_platform.cpp)
  target_link_libraries(field-networkd PRIVATE workflows field-network-options)
else()
  enable_testing()
  add_executable(policy-test tests/tests.cpp)
  target_link_libraries(policy-test PRIVATE policy field-network-options)
  add_test(NAME policy COMMAND policy-test)

  add_executable(lease-data-test tests/lease_data_tests.cpp)
  target_link_libraries(lease-data-test PRIVATE lease-core field-network-options)
  add_test(NAME lease-data COMMAND lease-data-test)

  add_executable(dhcp-hook-test tests/dhcp_hook_tests.cpp)
  target_link_libraries(dhcp-hook-test PRIVATE lease-core field-network-options)
  add_test(NAME dhcp-hook COMMAND dhcp-hook-test)

  if(UNIX)
    add_executable(resource-test tests/resource_tests.cpp)
    target_link_libraries(resource-test PRIVATE runtime-core field-network-options)
    add_test(NAME resources COMMAND resource-test)

    add_executable(wired-lease-test tests/wired_lease_tests.cpp)
    target_link_libraries(wired-lease-test PRIVATE workflows field-network-options)
    add_test(NAME wired-lease COMMAND wired-lease-test)

    add_executable(workflow-test tests/workflow_tests.cpp)
    target_link_libraries(workflow-test PRIVATE workflows field-network-options)
    add_test(NAME workflows COMMAND workflow-test)
  endif()
endif()
