add_library(field-network-options INTERFACE)

target_compile_options(field-network-options INTERFACE
  "$<$<COMPILE_LANG_AND_ID:CXX,GNU,Clang>:-Wall;-Wextra;-Werror;-fno-omit-frame-pointer>"
)

if(ANDROID AND CMAKE_ANDROID_ARCH_ABI STREQUAL "arm64-v8a")
  target_compile_options(field-network-options INTERFACE
    "$<$<COMPILE_LANG_AND_ID:CXX,GNU,Clang>:-mno-omit-leaf-frame-pointer>"
  )
endif()
