<#
.SYNOPSIS
Configures and builds the Android ARM64 field-network daemon.

.DESCRIPTION
Uses the SDK CMake 3.22.1, Ninja, and the selected NDK to configure a C++17
arm64-v8a/android-30 RelWithDebInfo build. After configuration, the script copies
the Android compile_commands.json to the repository root for clangd. This build
and copy do not constitute on-device network or SSH validation.

.PARAMETER Sdk
Android SDK root. Defaults to ANDROID_HOME.

.PARAMETER NdkVersion
NDK version directory under the SDK. Defaults to 28.2.13676358.

.PARAMETER OutputDirectory
CMake build directory. Defaults to rk3566-field-network-arm64 under the temp directory.

.PARAMETER ConfigureOnly
Stops before compilation. Configuration and the root compilation-database copy still occur.

.EXAMPLE
./node-serv/AIoT-rk3566/field-network/deploy/Build-Native.ps1 -Sdk $sdk -OutputDirectory "$PWD/out/native-android"

.EXAMPLE
./node-serv/AIoT-rk3566/field-network/deploy/Build-Native.ps1 -ConfigureOnly -OutputDirectory "$PWD/out/clangd-android"
#>
[CmdletBinding()]
param(
    [string] $Sdk = $env:ANDROID_HOME,
    [string] $NdkVersion = '28.2.13676358',
    [string] $OutputDirectory = (Join-Path $env:TEMP 'rk3566-field-network-arm64'),
    [switch] $ConfigureOnly
)

$ErrorActionPreference = 'Stop'
$cmake = Join-Path $Sdk 'cmake/3.22.1/bin/cmake.exe'
$ninja = Join-Path $Sdk 'cmake/3.22.1/bin/ninja.exe'
$toolchain = Join-Path $Sdk "ndk/$NdkVersion/build/cmake/android.toolchain.cmake"
foreach ($tool in $cmake, $ninja, $toolchain) {
    if (!(Test-Path -LiteralPath $tool -PathType Leaf)) { throw "Missing tool: $tool" }
}

& $cmake -S (Join-Path $PSScriptRoot '../native') -B $OutputDirectory -G Ninja "-DCMAKE_MAKE_PROGRAM=$ninja" "-DCMAKE_TOOLCHAIN_FILE=$toolchain" '-DANDROID_ABI=arm64-v8a' '-DANDROID_STL=c++_static' '-DANDROID_PLATFORM=android-30' '-DCMAKE_BUILD_TYPE=RelWithDebInfo' '-DCMAKE_EXPORT_COMPILE_COMMANDS=ON'
if ($LASTEXITCODE) { throw 'CMake configure failed' }
$repositoryRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../../../..'))
$compilationDatabase = Join-Path $OutputDirectory 'compile_commands.json'
Copy-Item -LiteralPath $compilationDatabase -Destination (Join-Path $repositoryRoot 'compile_commands.json') -Force
if ($ConfigureOnly) { return }
& $cmake --build $OutputDirectory --parallel 2
if ($LASTEXITCODE) { throw 'Native build failed' }
