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
$repositoryRoot = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$compilationDatabase = Join-Path $OutputDirectory 'compile_commands.json'
Copy-Item -LiteralPath $compilationDatabase -Destination (Join-Path $repositoryRoot 'compile_commands.json') -Force
if ($ConfigureOnly) { return }
& $cmake --build $OutputDirectory --parallel 2
if ($LASTEXITCODE) { throw 'Native build failed' }
