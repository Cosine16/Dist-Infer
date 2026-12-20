<#
.SYNOPSIS
Builds and publishes a paired field-network deployment and symbols release.

.DESCRIPTION
Builds the Android ARM64 daemon and APK, verifies source and ELF identity, and
creates a deployment ZIP plus a matching symbols ZIP. Both destinations must be
absent. The pair is validated before publication; a failed second move removes
only the newly published first output when its hash is still unchanged. No device
installation or on-device acceptance is performed.

.PARAMETER Version
Use the complete reviewed tag: vA.B.C or vA.B.C-suffix (v1.2.3-beta,
v1.2.3-rc.1). Lowercase v is required. The nonempty suffix accepts ASCII
letters, digits, dots and hyphens. Git forbids double dots, trailing dots
and a final .lock. Both ZIP names retain the exact version.

.PARAMETER Sdk
Android SDK root containing the required NDK, CMake, and Android build tools.

.PARAMETER Jdk
JDK root used by the APK build.

.PARAMETER Keystore
Existing signing keystore for a signed release. Required unless Evaluation is selected.

.PARAMETER Evaluation
Creates an evaluation APK with an ephemeral signature and an evaluation-labelled release.

.PARAMETER Alias
APK signing key alias. Defaults to fieldnet.

.PARAMETER UnsignedApk
Unsigned release APK assembled by Gradle. Omit to build via the compatibility script.

.PARAMETER NativeBuildReceipt
Optional sealed receipt for an IDE-built daemon. Repository, source, configuration, and ELF identity must still match.

.OUTPUTS
FileInfo objects for the published deployment and symbols ZIP archives.

.EXAMPLE
./node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1 -Version v1.0.0 -Sdk $sdk -Jdk $jdk -Keystore $keystore

.EXAMPLE
./node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1 -Version v1.0.0-rc.1 -Sdk $sdk -Jdk $jdk -Evaluation -NativeBuildReceipt $receipt

.NOTES
Release tags, outputs, and symbol-retention policy are defined in RELEASE.md.
#>
[CmdletBinding(DefaultParameterSetName = 'Signed')]
param(
    [Parameter(Mandatory)][ValidatePattern('(?-i)\Av[0-9]+\.[0-9]+\.[0-9]+(?:-(?!.*\.\.)(?!.*\.(?:lock)?\z)[A-Za-z0-9.-]+)?\z')]
    [string] $Version,
    [Parameter(Mandatory)][string] $Sdk,
    [Parameter(Mandatory)][string] $Jdk,
    [Parameter(Mandatory, ParameterSetName = 'Signed')][string] $Keystore,
    [Parameter(Mandatory, ParameterSetName = 'Evaluation')][switch] $Evaluation,
    [string] $Alias = 'fieldnet',
    [string] $UnsignedApk,
    [string] $NativeBuildReceipt
)

$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'NativeRelease.psm1') -Force
$source = Split-Path $PSScriptRoot -Parent
$repo = [IO.Path]::GetFullPath((Join-Path $source '../../..'))
$sdkFull = [IO.Path]::GetFullPath($Sdk)
$label = if ($Evaluation) { "$Version-evaluation" } else { $Version }
$name = "field-network-$label-arm64-v8a"
$build = Join-Path $repo "out/build/$name"
$bin = Join-Path $repo "out/bin/arm64-v8a/$label"
$dist = Join-Path $repo 'dist'
$archive = Join-Path $dist "$name.zip"
$symbolsArchive = Join-Path $dist "$name-symbols.zip"
Assert-NativeReleaseDestinationsAvailable -DeploymentDestination $archive -SymbolsDestination $symbolsArchive

$ndkVersion = '28.2.13676358'
$llvm = Join-Path $sdkFull "ndk/$ndkVersion/toolchains/llvm/prebuilt/windows-x86_64/bin"
$readElf = Join-Path $llvm 'llvm-readelf.exe'
$strip = Join-Path $llvm 'llvm-strip.exe'
$receiptData = $null
if ($NativeBuildReceipt) {
    $receiptData = Read-NativeJson -Path $NativeBuildReceipt
    if ($receiptData.schemaVersion -ne 1 -or $receiptData.state -ne 'sealed' -or !$receiptData.buildCompleted) {
        throw 'Native build receipt is not sealed with an explicit completed-build assertion'
    }
    if ([IO.Path]::GetFullPath($receiptData.repositoryRoot) -ne $repo -or
        [IO.Path]::GetFullPath($receiptData.sdk) -ne $sdkFull -or
        $receiptData.ndkVersion -ne $ndkVersion) {
        throw 'Native build receipt repository, SDK, or NDK does not match this release'
    }
    $build = [IO.Path]::GetFullPath($receiptData.buildDirectory)
    $sourceSnapshot = @($receiptData.sources)
    $gitState = $receiptData.git
} else {
    $sourceSnapshot = @(New-NativeSourceSnapshot -RepositoryRoot $repo)
    $gitState = Get-NativeGitState -RepositoryRoot $repo
}

$workRoot = Join-Path $repo 'out/release-work'
[IO.Directory]::CreateDirectory($workRoot) | Out-Null
$work = Join-Path $workRoot ("release-" + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($work) | Out-Null
try {
    Assert-NativeSourceSnapshot -RepositoryRoot $repo -Expected $sourceSnapshot
    Assert-NativeGitState -RepositoryRoot $repo -Expected $gitState
    if (!$receiptData) {
        & "$PSScriptRoot/Build-Native.ps1" -Sdk $sdkFull -NdkVersion $ndkVersion -OutputDirectory $build
    }

    Assert-NativeSourceSnapshot -RepositoryRoot $repo -Expected $sourceSnapshot
    Assert-NativeGitState -RepositoryRoot $repo -Expected $gitState
    $builtBinary = Join-Path $build 'field-networkd'
    $buildDescription = Get-NativeBuildDescription -RepositoryRoot $repo -BuildDirectory $build -Sdk $sdkFull -NdkVersion $ndkVersion
    $builtMetadata = Get-NativeElfMetadata -ReadElf $readElf -Elf $builtBinary
    Assert-NativeElfIdentity -Metadata $builtMetadata -RequireDebugInfo
    $builtHash = Get-NativeFileHash -Path $builtBinary
    if ($receiptData) {
        if ($builtHash -ne $receiptData.elf.sha256 -or $builtMetadata.buildId -ne $receiptData.elf.buildId) {
            throw 'IDE-built ELF hash or Build ID differs from the sealed receipt'
        }
        foreach ($property in @('abi', 'platform', 'stl', 'buildType', 'ndkVersion', 'cmakeVersion', 'clangVersion', 'cacheSha256')) {
            if ($buildDescription.$property -ne $receiptData.build.$property) {
                throw "IDE-built native configuration differs from the sealed receipt: $property"
            }
        }
    }

    New-Item -ItemType Directory -Force -Path $bin, $dist | Out-Null
    $binary = Join-Path $bin 'field-networkd'
    $null = Invoke-NativeProcess -FilePath $strip -Arguments @('--strip-debug', '-o', $binary, $builtBinary)
    $deployedMetadata = Get-NativeElfMetadata -ReadElf $readElf -Elf $binary
    Assert-NativeElfIdentity -Metadata $deployedMetadata
    if ($deployedMetadata.buildId -ne $builtMetadata.buildId) {
        throw 'Stripping changed the field-networkd Build ID'
    }

    $apk = Join-Path $bin 'fieldnet.apk'
    $apkArgs = @{ Sdk = $sdkFull; Jdk = $Jdk; OutputApk = $apk; Alias = $Alias; WorkDirectory = $build }
    if ($PSBoundParameters.ContainsKey("UnsignedApk")) {
        $apkArgs.UnsignedApk = (Resolve-Path -LiteralPath $UnsignedApk -ErrorAction Stop).Path
    }
    if (!$Evaluation) { $apkArgs.Keystore = (Resolve-Path -LiteralPath $Keystore).Path }
    & "$source/android/build.ps1" @apkArgs | Out-Host
    Assert-NativeSourceSnapshot -RepositoryRoot $repo -Expected $sourceSnapshot
    Assert-NativeGitState -RepositoryRoot $repo -Expected $gitState

    $stage = Join-Path $work 'deployment'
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
            [IO.File]::WriteAllText($target, $content, [Text.UTF8Encoding]::new($false))
        }
        '{0}  {1}' -f (Get-NativeFileHash -Path $target), $entry.Key
    }
    [IO.File]::WriteAllText((Join-Path $stage 'SHA256SUMS'), (($checksums -join "`n") + "`n"), [Text.UTF8Encoding]::new($false))
    $stagedArchive = Join-Path $work "$name.zip"
    New-NativeZipArchive -SourceDirectory $stage -OutputPath $stagedArchive
    Assert-NativeArchiveMatchesDirectory -ArchivePath $stagedArchive -SourceDirectory $stage -WorkRoot $work

    $stagedSymbols = Join-Path $work "$name-symbols.zip"
    New-NativeSymbolsArchive -RepositoryRoot $repo -SourceSnapshot $sourceSnapshot -GitState $gitState `
        -BuildDescription $buildDescription -Version $Version -Label $label -Evaluation ([bool]$Evaluation) `
        -UnstrippedElf $builtBinary -DeployedElf $binary -ReadElf $readElf -OutputPath $stagedSymbols -WorkRoot $work
    Assert-NativeSourceSnapshot -RepositoryRoot $repo -Expected $sourceSnapshot
    Assert-NativeGitState -RepositoryRoot $repo -Expected $gitState
    Publish-NativeReleasePair -StagedDeploymentArchive $stagedArchive -StagedSymbolsArchive $stagedSymbols `
        -DeploymentDestination $archive -SymbolsDestination $symbolsArchive
    Get-Item -LiteralPath $archive, $symbolsArchive
} finally {
    if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force }
}
