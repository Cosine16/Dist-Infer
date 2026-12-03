cmake_minimum_required(VERSION 3.22)

project(field_network LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_EXPORT_COMPILE_COMMANDS ON CACHE BOOL "Export compiler commands for clangd")

add_library(policy STATIC policy.cpp config.cpp)
add_library(lease-core STATIC lease_data.cpp dhcp_hook.cpp)
add_library(runtime-core STATIC resources.cpp process.cpp runtime.cpp network_utils.cpp)
add_library(workflows STATIC
  lease.cpp
  wired_recovery.cpp
  wireless_recovery.cpp
  ssh_supervisor.cpp
  configuration_coordinator.cpp
  status_reporting.cpp
)

target_link_libraries(workflows PUBLIC policy lease-core runtime-core)

foreach(target policy lease-core runtime-core workflows)
  target_compile_options(${target} PRIVATE -Wall -Wextra -Werror)
endforeach()

if(ANDROID)
  add_executable(field-networkd main.cpp platform.cpp lease_platform.cpp)
  target_link_libraries(field-networkd PRIVATE workflows)
  target_compile_options(field-networkd PRIVATE -Wall -Wextra -Werror)
else()
  enable_testing()
  add_executable(policy-test tests.cpp)
  target_link_libraries(policy-test PRIVATE policy)
  add_test(NAME policy COMMAND policy-test)

  add_executable(lease-data-test lease_data_tests.cpp)
  target_link_libraries(lease-data-test PRIVATE lease-core)
  add_test(NAME lease-data COMMAND lease-data-test)

  add_executable(dhcp-hook-test dhcp_hook_tests.cpp)
  target_link_libraries(dhcp-hook-test PRIVATE lease-core)
  add_test(NAME dhcp-hook COMMAND dhcp-hook-test)

  if(UNIX)
    add_executable(resource-test resource_tests.cpp)
    target_link_libraries(resource-test PRIVATE runtime-core)
    add_test(NAME resources COMMAND resource-test)

    add_executable(wired-lease-test wired_lease_tests.cpp)
    target_link_libraries(wired-lease-test PRIVATE workflows)
    add_test(NAME wired-lease COMMAND wired-lease-test)

    add_executable(workflow-test workflow_tests.cpp)
    target_link_libraries(workflow-test PRIVATE workflows)
    add_test(NAME workflows COMMAND workflow-test)
  endif()
endif()
