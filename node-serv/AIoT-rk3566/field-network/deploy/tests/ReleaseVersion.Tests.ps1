# Exercise parameter binding and the real destination check without signing or building.
$ErrorActionPreference = 'Stop'
$root = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString('N'))
$deploy = Join-Path $root 'node-serv/AIoT-rk3566/field-network/deploy'
$dist = Join-Path $root 'dist'
try {
    New-Item -ItemType Directory -Path $deploy, $dist | Out-Null
    Copy-Item "$PSScriptRoot/../Build-Release.ps1", "$PSScriptRoot/../NativeRelease.psm1" -Destination $deploy
    $scriptPath = Join-Path $deploy 'Build-Release.ps1'
    foreach ($version in 'v1.2.3', 'v1.2.3-beta', 'v1.2.3-rc.1', 'v1.2.3-test-A') {
        foreach ($suffix in '-symbols.zip', '.zip') {
            $path = Join-Path $dist "field-network-$version-arm64-v8a$suffix"
            New-Item -ItemType File -Path $path | Out-Null
            try {
                & $scriptPath -Version $version -Sdk $root -Jdk $root -Keystore dummy -NativeBuildReceipt missing
                throw "Expected destination check for $version"
            } catch {
                if ($_.Exception.Message -cne "Release destination already exists: $path") { throw }
            }
        }
    }
    foreach ($version in '1.2.3', 'V1.2.3', 'v1.2.3-', 'v1.2.3.4', 'v1.2', 'v1.2.3-a b', 'v1.2.3-rc+1', 'v1.2.3-a..b', 'v1.2.3-beta.', 'v1.2.3-rc.lock', ("v1.2.3" + [char]10)) {
        try {
            & $scriptPath -Version $version -Sdk $root -Jdk $root -Keystore dummy -NativeBuildReceipt missing
            throw "Unexpected acceptance of $version"
        } catch [System.Management.Automation.ParameterBindingException] {
            if ($_.Exception.ParameterName -ne 'Version') { throw }
        }
    }
    'Release version checks passed'
} finally {
    if (Test-Path -LiteralPath $root) { Remove-Item -LiteralPath $root -Force -Recurse }
}
