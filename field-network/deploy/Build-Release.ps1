[CmdletBinding(DefaultParameterSetName = 'Signed')]
param(
    [Parameter(Mandatory)][ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+(?:-[a-zA-Z0-9]+(?:[.-][a-zA-Z0-9]+)*)?$')]
    [string] $Version,
    [Parameter(Mandatory)][string] $Sdk,
    [Parameter(Mandatory)][string] $Jdk,
    [Parameter(Mandatory, ParameterSetName = 'Signed')][string] $Keystore,
    [Parameter(Mandatory, ParameterSetName = 'Evaluation')][switch] $Evaluation,
    [string] $Alias = 'fieldnet'
)

$ErrorActionPreference = 'Stop'
$source = Split-Path $PSScriptRoot -Parent
$repo = Split-Path $source -Parent
$label = if ($Evaluation) { "$Version-evaluation" } else { $Version }
$name = "field-network-$label-arm64-v8a"
$build = Join-Path $repo "out/build/$name"
$bin = Join-Path $repo "out/bin/arm64-v8a/$label"
$dist = Join-Path $repo 'dist'
$archive = Join-Path $dist "$name.zip"
if (Test-Path -LiteralPath $archive) { throw "Archive already exists: $archive" }

$ndkVersion = '28.2.13676358'
$llvm = Join-Path $Sdk "ndk/$ndkVersion/toolchains/llvm/prebuilt/windows-x86_64/bin"
& "$PSScriptRoot/Build-Native.ps1" -Sdk $Sdk -NdkVersion $ndkVersion -OutputDirectory $build
New-Item -ItemType Directory -Force -Path $bin, $dist | Out-Null
$binary = Join-Path $bin 'field-networkd'
& "$llvm/llvm-strip.exe" --strip-debug -o $binary (Join-Path $build 'field-networkd')
if ($LASTEXITCODE) { throw 'Failed to strip Android binary' }
$elf = & "$llvm/llvm-readelf.exe" -h $binary
if ($LASTEXITCODE -or ($elf -join "`n") -notmatch '(?m)^\s*Machine:\s*AArch64\s*$') {
    throw 'Expected an AArch64 Android binary'
}

$apk = Join-Path $bin 'fieldnet.apk'
$apkArgs = @{ Sdk = $Sdk; Jdk = $Jdk; OutputApk = $apk; Alias = $Alias; WorkDirectory = $build }
if (!$Evaluation) { $apkArgs.Keystore = (Resolve-Path -LiteralPath $Keystore).Path }
& "$source/android/build.ps1" @apkArgs | Out-Host

$stage = Join-Path $build ("package-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
$files = [ordered]@{
    'bin/field-networkd' = $binary
    'bin/fieldnet.apk' = $apk
    'bin/fieldnetctl' = "$source/config/fieldnetctl"
    'init/rk3566_field_network.rc' = "$PSScriptRoot/rk3566_field_network.rc"
    'init/fieldnet-config.rc' = "$source/config/fieldnet-config.rc"
    'init/rk3566_tailscale.rc' = "$source/remote/rk3566_tailscale.rc"
    'remote/install-node.sh' = "$source/remote/install-node.sh"
    'remote/start-node.sh' = "$source/remote/start-node.sh"
    'install-init.sh' = "$PSScriptRoot/install-init.sh"
    'INTERFACES.md' = "$source/INTERFACES.md"
    'RELEASE.md' = "$PSScriptRoot/RELEASE.md"
}
$checksums = foreach ($entry in $files.GetEnumerator()) {
    $target = Join-Path $stage $entry.Key
    New-Item -ItemType Directory -Force -Path (Split-Path $target -Parent) | Out-Null
    if ($entry.Key -in 'bin/field-networkd', 'bin/fieldnet.apk') {
        Copy-Item -LiteralPath $entry.Value -Destination $target
    } else {
        $content = [IO.File]::ReadAllText($entry.Value).Replace("`r`n", "`n")
        [IO.File]::WriteAllText($target, $content)
    }
    '{0}  {1}' -f (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant(), $entry.Key
}
[IO.File]::WriteAllText((Join-Path $stage 'SHA256SUMS'), (($checksums -join "`n") + "`n"))
$stagedArchive = Join-Path $stage '..' "$name-$([guid]::NewGuid().ToString('N')).zip"
[IO.Compression.ZipFile]::CreateFromDirectory($stage, $stagedArchive)
[IO.File]::Move($stagedArchive, $archive)
Get-Item -LiteralPath $archive
