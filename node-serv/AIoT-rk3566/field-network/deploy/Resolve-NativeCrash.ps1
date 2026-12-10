<#
.SYNOPSIS
Symbolizes a native tombstone offline against its matching symbols archive.

.DESCRIPTION
Safely extracts the symbols ZIP, verifies package and ELF identity, and requires
one consistent target-module Build ID before invoking llvm-symbolizer. An explicit
frame Build ID must match; a missing frame ID uses that verified module identity.
Only relative PCs belonging to field-networkd are symbolized; other modules and
unsupported frames retain their original records. The output directory must not
exist. Success produces report.json and the matching source snapshot.

.PARAMETER Tombstone
Existing UTF-8 tombstone text file. Alias: TombstonePath.

.PARAMETER SymbolsArchive
Matching symbols ZIP produced by Build-Release.ps1. Alias: SymbolsPath.

.PARAMETER OutputDirectory
New report directory. Existing paths are rejected and never overwritten.

.PARAMETER Sdk
Android SDK root used to locate NDK tools. Defaults to ANDROID_HOME.

.PARAMETER NdkVersion
NDK version directory. Defaults to 28.2.13676358.

.PARAMETER ReadElfPath
Optional explicit llvm-readelf path; overrides SDK-based discovery.

.PARAMETER SymbolizerPath
Optional explicit llvm-symbolizer path; overrides SDK-based discovery.

.OUTPUTS
A FileInfo for the new report.json. The report directory also retains the source snapshot.

.EXAMPLE
./node-serv/AIoT-rk3566/field-network/deploy/Resolve-NativeCrash.ps1 -Tombstone $tombstone -SymbolsArchive $symbolsZip -Sdk $sdk -OutputDirectory "$PWD/out/crash-report"

.NOTES
The tombstone and symbols archive are read-only inputs. Temporary extraction and
report staging are cleaned on failure. A missing module Build ID or any explicit
Build ID mismatch fails before symbolization.
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory)][Alias('TombstonePath')][string] $Tombstone,
    [Parameter(Mandatory)][Alias('SymbolsPath')][string] $SymbolsArchive,
    [Parameter(Mandatory)][string] $OutputDirectory,
    [string] $Sdk = $env:ANDROID_HOME,
    [string] $NdkVersion = '28.2.13676358',
    [string] $ReadElfPath,
    [string] $SymbolizerPath
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0
Import-Module (Join-Path $PSScriptRoot 'NativeRelease.psm1') -Force
$tombstoneFull = [IO.Path]::GetFullPath($Tombstone)
$archiveFull = [IO.Path]::GetFullPath($SymbolsArchive)
$outputFull = [IO.Path]::GetFullPath($OutputDirectory)
if (!(Test-Path -LiteralPath $tombstoneFull -PathType Leaf)) { throw "Tombstone is missing: $tombstoneFull" }
if (!(Test-Path -LiteralPath $archiveFull -PathType Leaf)) { throw "Symbols ZIP is missing: $archiveFull" }
if (Test-Path -LiteralPath $outputFull) { throw "Crash report destination already exists: $outputFull" }

$llvm = if ($Sdk) { Join-Path $Sdk "ndk/$NdkVersion/toolchains/llvm/prebuilt/windows-x86_64/bin" } else { $null }
if (!$ReadElfPath) {
    if (!$llvm) { throw 'Supply -Sdk or -ReadElfPath' }
    $ReadElfPath = Join-Path $llvm 'llvm-readelf.exe'
}
if (!$SymbolizerPath) {
    if (!$llvm) { throw 'Supply -Sdk or -SymbolizerPath' }
    $SymbolizerPath = Join-Path $llvm 'llvm-symbolizer.exe'
}
foreach ($tool in @($ReadElfPath, $SymbolizerPath)) {
    if (!(Test-Path -LiteralPath $tool -PathType Leaf)) { throw "Native diagnostic tool is missing: $tool" }
}

$parent = [IO.Path]::GetDirectoryName($outputFull)
[IO.Directory]::CreateDirectory($parent) | Out-Null
$work = Join-Path $parent ('.native-crash-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($work) | Out-Null
try {
    $extracted = Join-Path $work 'symbols'
    Expand-NativeArchiveSafely -ArchivePath $archiveFull -Destination $extracted
    $package = Read-NativeSymbolsDirectory -ExtractedRoot $extracted -ReadElf $ReadElfPath
    $manifest = $package.Manifest
    $moduleName = [string]$manifest.module.name
    $lines = [IO.File]::ReadAllLines($tombstoneFull, [Text.Encoding]::UTF8)
    $targetPattern = '(?i)[/\\\s]' + [regex]::Escape($moduleName) + '(?=\s|\(|$)'
    $idPattern = '(?i)\bBuild\s*Id:\s*''?(?<id>[0-9a-f]+)'
    $targetBuildIds = @()
    foreach ($line in $lines) {
        $idMatch = [regex]::Match($line, $idPattern)
        if ($line -match $targetPattern -and $idMatch.Success) {
            $targetBuildIds += $idMatch.Groups['id'].Value.ToLowerInvariant()
        }
    }
    $targetBuildIds = @($targetBuildIds | Sort-Object -Unique)
    if ($targetBuildIds.Count -eq 0) { throw "Tombstone has no verifiable Build ID for $moduleName" }
    if ($targetBuildIds.Count -ne 1) { throw "Tombstone contains conflicting Build IDs for $moduleName" }
    $expectedBuildId = ([string]$manifest.module.buildId).ToLowerInvariant()
    if ($targetBuildIds[0] -ne $expectedBuildId) {
        throw "Tombstone target-module Build ID $($targetBuildIds[0]) does not match symbols Build ID $expectedBuildId"
    }

    $frames = [Collections.Generic.List[object]]::new()
    $framePattern = '^\s*#(?<index>\d+)\s+pc\s+(?:0x)?(?<pc>[0-9a-fA-F]{1,16})\s+(?<module>\S+)(?<detail>.*)$'
    foreach ($line in $lines) {
        if ($line -notmatch '^\s*#\d+\s+') { continue }
        $match = [regex]::Match($line, $framePattern)
        $frame = [pscustomobject][ordered]@{
            raw = $line
            index = $null
            target = $false
            status = 'unsupported-frame'
            module = $null
            relativePc = $null
            detail = $null
            buildId = $null
            function = $null
            symbolizerLocation = $null
            sourceSnapshotPath = $null
            sourceRepositoryPath = $null
            sourceLine = $null
            sourceColumn = $null
            inlineFrames = @()
            rawSymbolizerOutput = @()
        }
        if ($match.Success) {
            $module = $match.Groups['module'].Value
            $name = $module -replace '^.*[\\/]', ''
            $frame.index = [int]$match.Groups['index'].Value
            $frame.module = $module
            $frame.relativePc = '0x' + $match.Groups['pc'].Value.ToLowerInvariant()
            $frame.detail = $match.Groups['detail'].Value.Trim()
            $frame.target = $name.Equals($moduleName, [StringComparison]::Ordinal)
            $frame.status = if ($frame.target) { 'pending' } else { 'other-module' }
            $idMatch = [regex]::Match($line, $idPattern)
            if ($idMatch.Success) { $frame.buildId = $idMatch.Groups['id'].Value.ToLowerInvariant() }
        }
        $frames.Add($frame)
    }

    $targetFrames = @($frames | Where-Object { $_.target })
    if (!$targetFrames.Count) { throw "Tombstone contains no parseable $moduleName backtrace frame" }
    foreach ($frame in $targetFrames) {
        if ($frame.buildId -and $frame.buildId -ne $expectedBuildId) {
            throw "Target frame Build ID $($frame.buildId) does not match the verified module Build ID"
        }
        $frame.buildId = $expectedBuildId
    }

    $finalSourceRoot = Join-Path $outputFull 'symbols/source'
    foreach ($frame in $targetFrames) {
        $arguments = @('--relative-address', '--demangle', '--functions=linkage', '--inlines', "--obj=$($package.ElfPath)", $frame.relativePc)
        $symbolized = @(Invoke-NativeProcess -FilePath $SymbolizerPath -Arguments $arguments)
        $frame.rawSymbolizerOutput = $symbolized
        $symbolLines = @($symbolized | Where-Object { ![string]::IsNullOrWhiteSpace($_.ToString()) } | ForEach-Object { $_.ToString() })
        if ($symbolLines.Count -lt 2 -or $symbolLines.Count % 2 -ne 0) {
            $frame.status = 'unsupported-symbolizer-output'
            continue
        }
        $decoded = @()
        for ($index = 0; $index -lt $symbolLines.Count; $index += 2) {
            $decoded += [pscustomobject]@{
                function = $symbolLines[$index]
                location = $symbolLines[$index + 1]
            }
        }
        $frame.inlineFrames = $decoded
        $frame.function = $decoded[0].function
        $frame.symbolizerLocation = $decoded[0].location
        if ($frame.function -eq '??' -or $frame.symbolizerLocation -match '^\?\?:0(?::0)?$') {
            $frame.status = 'unresolved'
            continue
        }
        $frame.status = 'symbolized'
        $source = Resolve-NativeSnapshotSource -Manifest $manifest -SourceRoot $package.SourceRoot `
            -SymbolizerLocation $frame.symbolizerLocation
        if ($source) {
            $frame.sourceSnapshotPath = Resolve-NativeRepositoryPath -RepositoryRoot $finalSourceRoot -RelativePath $source.RepositoryPath
            $frame.sourceRepositoryPath = $source.RepositoryPath
            $frame.sourceLine = $source.Line
            $frame.sourceColumn = $source.Column
        } else {
            $frame.status = 'symbolized-source-unavailable'
        }
    }

    $report = [ordered]@{
        schemaVersion = 1
        tombstone = $tombstoneFull
        symbolsArchive = $archiveFull
        release = $manifest.release
        build = $manifest.build
        git = $manifest.git
        module = $manifest.module
        targetBuildIdVerified = $true
        sourceRoot = $finalSourceRoot
        note = 'Only target-module relative PCs were symbolized; other modules and unsupported frames retain their original records.'
        frames = @($frames)
    }
    $reportPath = Join-Path $work 'report.json'
    Write-NativeJson -Value $report -Path $reportPath -CreateNew
    [IO.Directory]::Move($work, $outputFull)
    Get-Item -LiteralPath (Join-Path $outputFull 'report.json')
} finally {
    if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force }
}
