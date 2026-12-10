$ErrorActionPreference = 'Stop'

function Get-NativeFileHash {
    param([Parameter(Mandatory)][string] $Path)
    $stream = [IO.File]::OpenRead($Path)
    try {
        $sha = [Security.Cryptography.SHA256]::Create()
        try { $hash = $sha.ComputeHash($stream) } finally { $sha.Dispose() }
    } finally { $stream.Dispose() }
    return ([BitConverter]::ToString($hash)).Replace('-', '').ToLowerInvariant()
}

function Invoke-NativeProcess {
    param(
        [Parameter(Mandatory)][string] $FilePath,
        [string[]] $Arguments = @()
    )

    if (!(Get-Command -Name $FilePath -ErrorAction SilentlyContinue)) { throw "Missing tool: $FilePath" }
    $global:LASTEXITCODE = 0
    $output = @(& $FilePath @Arguments 2>&1 | ForEach-Object { $_.ToString() })
    $exitCode = $LASTEXITCODE
    if ($exitCode -ne 0) {
        throw "$([IO.Path]::GetFileName($FilePath)) exited with code $exitCode`: $(($output -join "`n").Trim())"
    }
    return $output
}

function Write-NativeJson {
    param(
        [Parameter(Mandatory)][object] $Value,
        [Parameter(Mandatory)][string] $Path,
        [switch] $CreateNew
    )

    $json = ConvertTo-Json -InputObject $Value -Depth 12
    $bytes = [Text.UTF8Encoding]::new($false).GetBytes($json + "`n")
    $mode = if ($CreateNew) { [IO.FileMode]::CreateNew } else { [IO.FileMode]::Create }
    $stream = [IO.File]::Open($Path, $mode, [IO.FileAccess]::Write, [IO.FileShare]::None)
    try {
        $stream.Write($bytes, 0, $bytes.Length)
    } finally {
        $stream.Dispose()
    }
}

function Read-NativeJson {
    param([Parameter(Mandatory)][string] $Path)
    return ConvertFrom-Json -InputObject ([IO.File]::ReadAllText($Path, [Text.Encoding]::UTF8))
}

function Get-NativeRepositoryPath {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][string] $Path
    )

    $root = [IO.Path]::GetFullPath($RepositoryRoot).TrimEnd([char[]]"\//")
    $full = [IO.Path]::GetFullPath($Path)
    $prefix = $root + [IO.Path]::DirectorySeparatorChar
    if (!$full.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path is outside the repository: $full"
    }
    return $full.Substring($prefix.Length).Replace('\', '/')
}

function Resolve-NativeRepositoryPath {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][string] $RelativePath
    )

    if ($RelativePath -match '^[a-zA-Z]:' -or $RelativePath.StartsWith('/') -or $RelativePath.StartsWith('\')) {
        throw "Absolute repository path is not allowed: $RelativePath"
    }
    $segments = $RelativePath.Replace('\', '/').Split('/')
    if ($segments -contains '..' -or $segments -contains '.') {
        throw "Traversal in repository path is not allowed: $RelativePath"
    }
    $root = [IO.Path]::GetFullPath($RepositoryRoot)
    $full = [IO.Path]::GetFullPath((Join-Path $root $RelativePath))
    $prefix = $root.TrimEnd([char[]]"\//") + [IO.Path]::DirectorySeparatorChar
    if (!$full.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path escapes the repository: $RelativePath"
    }
    return $full
}

function Get-NativeSourceFiles {
    param([Parameter(Mandatory)][string] $RepositoryRoot)

    $required = @(
        'node-serv/AIoT-rk3566/field-network/native/CMakeLists.txt',
        'node-serv/AIoT-rk3566/field-network/android/build.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/Build-Native.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/NativeBuildReceipt.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/NativeRelease.psm1',
        'node-serv/AIoT-rk3566/field-network/deploy/Resolve-NativeCrash.ps1'
    )
    $relative = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
    foreach ($item in $required) {
        $path = Resolve-NativeRepositoryPath -RepositoryRoot $RepositoryRoot -RelativePath $item
        if (!(Test-Path -LiteralPath $path -PathType Leaf)) {
            throw "Required native build input is missing: $item"
        }
        [void]$relative.Add($item)
    }

    $patterns = @(
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native'; Filter = '*.cpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native'; Filter = '*.hpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/cmake'; Filter = '*.cmake' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/src'; Filter = '*.cpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/src'; Filter = '*.hpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/tests'; Filter = '*.cpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/tests'; Filter = '*.hpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/tools'; Filter = '*.cpp' },
        @{ Directory = 'node-serv/AIoT-rk3566/field-network/native/tools'; Filter = '*.hpp' }
    )
    foreach ($pattern in $patterns) {
        $directory = Resolve-NativeRepositoryPath -RepositoryRoot $RepositoryRoot -RelativePath $pattern.Directory
        if (!(Test-Path -LiteralPath $directory -PathType Container)) { continue }
        foreach ($file in Get-ChildItem -LiteralPath $directory -Filter $pattern.Filter -File) {
            $item = Get-NativeRepositoryPath -RepositoryRoot $RepositoryRoot -Path $file.FullName
            [void]$relative.Add($item)
        }
    }
    return @($relative | Sort-Object)
}

function New-NativeSourceSnapshot {
    param([Parameter(Mandatory)][string] $RepositoryRoot)

    $snapshot = foreach ($relative in Get-NativeSourceFiles -RepositoryRoot $RepositoryRoot) {
        $path = Resolve-NativeRepositoryPath -RepositoryRoot $RepositoryRoot -RelativePath $relative
        $file = Get-Item -LiteralPath $path
        [pscustomobject][ordered]@{
            path = $relative
            sha256 = (Get-NativeFileHash -Path $path)
            size = $file.Length
        }
    }
    return @($snapshot)
}

function Assert-NativeSourceSnapshot {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][object[]] $Expected
    )

    $current = @(New-NativeSourceSnapshot -RepositoryRoot $RepositoryRoot)
    if ($current.Count -ne $Expected.Count) {
        throw "Native input set changed: expected $($Expected.Count) files, found $($current.Count)"
    }
    $byPath = @{}
    foreach ($item in $current) { $byPath[$item.path] = $item }
    foreach ($expectedItem in $Expected) {
        $actual = $byPath[$expectedItem.path]
        if ($null -eq $actual) { throw "Native input is missing: $($expectedItem.path)" }
        if ($actual.sha256 -ne $expectedItem.sha256 -or $actual.size -ne $expectedItem.size) {
            throw "Native input changed: $($expectedItem.path)"
        }
    }
}

function Copy-NativeSourceSnapshot {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][object[]] $Expected,
        [Parameter(Mandatory)][string] $Destination
    )

    Assert-NativeSourceSnapshot -RepositoryRoot $RepositoryRoot -Expected $Expected
    foreach ($item in $Expected) {
        $source = Resolve-NativeRepositoryPath -RepositoryRoot $RepositoryRoot -RelativePath $item.path
        $target = Resolve-NativeRepositoryPath -RepositoryRoot $Destination -RelativePath $item.path
        [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($target)) | Out-Null
        Copy-Item -LiteralPath $source -Destination $target
    }
}

function Get-NativeGitState {
    param([Parameter(Mandatory)][string] $RepositoryRoot)

    $commit = @(Invoke-NativeProcess -FilePath 'git' -Arguments @('-C', $RepositoryRoot, 'rev-parse', 'HEAD'))
    $paths = @(
        'node-serv/AIoT-rk3566/field-network/native',
        'node-serv/AIoT-rk3566/field-network/android/build.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/Build-Native.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/NativeBuildReceipt.ps1',
        'node-serv/AIoT-rk3566/field-network/deploy/NativeRelease.psm1',
        'node-serv/AIoT-rk3566/field-network/deploy/Resolve-NativeCrash.ps1'
    )
    $statusArgs = @('-C', $RepositoryRoot, 'status', '--porcelain', '--untracked-files=all', '--') + $paths
    $status = @(Invoke-NativeProcess -FilePath 'git' -Arguments $statusArgs)
    return [pscustomobject][ordered]@{
        commit = ($commit -join '').Trim()
        dirty = [bool](@($status | Where-Object { $_ -and $_.ToString().Trim() }).Count)
        relevantStatus = @($status)
    }
}

function Assert-NativeGitState {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][object] $Expected
    )

    $current = Get-NativeGitState -RepositoryRoot $RepositoryRoot
    if ($current.commit -ne $Expected.commit -or $current.dirty -ne $Expected.dirty -or
        (@($current.relevantStatus) -join "`n") -ne (@($Expected.relevantStatus) -join "`n")) {
        throw 'Relevant Git commit or dirty state changed during the native build/package operation'
    }
}

function Get-NativeBuildConfiguration {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][string] $BuildDirectory,
        [Parameter(Mandatory)][string] $Sdk,
        [Parameter(Mandatory)][string] $NdkVersion
    )

    $cachePath = Join-Path $BuildDirectory 'CMakeCache.txt'
    if (!(Test-Path -LiteralPath $cachePath -PathType Leaf)) {
        throw "Native CMake cache is missing: $cachePath"
    }
    $values = @{}
    foreach ($line in [IO.File]::ReadAllLines($cachePath)) {
        if ($line -match '^([A-Za-z0-9_]+):[^=]*=(.*)$') {
            $values[$matches[1]] = $matches[2]
        }
    }
    $required = @(
        'ANDROID_ABI', 'ANDROID_PLATFORM', 'ANDROID_STL', 'CMAKE_BUILD_TYPE',
        'CMAKE_TOOLCHAIN_FILE', 'CMAKE_HOME_DIRECTORY', 'CMAKE_CXX_COMPILER'
    )
    foreach ($name in $required) {
        if (!$values.ContainsKey($name) -or !$values[$name]) {
            throw "Native CMake cache lacks $name"
        }
    }

    $expected = @{
        ANDROID_ABI = 'arm64-v8a'
        ANDROID_PLATFORM = 'android-30'
        ANDROID_STL = 'c++_static'
        CMAKE_BUILD_TYPE = 'RelWithDebInfo'
    }
    foreach ($name in $expected.Keys) {
        if ($values[$name] -ne $expected[$name]) {
            throw "Unexpected native build setting $name=$($values[$name]); expected $($expected[$name])"
        }
    }

    $expectedToolchain = [IO.Path]::GetFullPath((Join-Path $Sdk "ndk/$NdkVersion/build/cmake/android.toolchain.cmake"))
    $actualToolchain = [IO.Path]::GetFullPath($values['CMAKE_TOOLCHAIN_FILE'])
    if (!$actualToolchain.Equals($expectedToolchain, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Native build used an unexpected toolchain: $actualToolchain"
    }
    $expectedHome = [IO.Path]::GetFullPath((Join-Path $RepositoryRoot 'node-serv/AIoT-rk3566/field-network/native'))
    $actualHome = [IO.Path]::GetFullPath($values['CMAKE_HOME_DIRECTORY'])
    if (!$actualHome.Equals($expectedHome, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Native build used an unexpected source directory: $actualHome"
    }
    if (!(Test-Path -LiteralPath $actualToolchain -PathType Leaf)) {
        throw "Native Android toolchain is missing: $actualToolchain"
    }
    $ndkRoot = [IO.Path]::GetFullPath((Join-Path $Sdk "ndk/$NdkVersion"))
    $compiler = [IO.Path]::GetFullPath($values['CMAKE_CXX_COMPILER'])
    $ndkPrefix = $ndkRoot.TrimEnd([char[]]"\//") + [IO.Path]::DirectorySeparatorChar
    if (!$compiler.StartsWith($ndkPrefix, [StringComparison]::OrdinalIgnoreCase) -or
        !(Test-Path -LiteralPath $compiler -PathType Leaf)) {
        throw "Native C++ compiler is outside the selected NDK or missing: $compiler"
    }
    foreach ($name in 'CMAKE_CACHE_MAJOR_VERSION', 'CMAKE_CACHE_MINOR_VERSION', 'CMAKE_CACHE_PATCH_VERSION') {
        if (!$values.ContainsKey($name)) { throw "Native CMake cache lacks $name" }
    }

    return [pscustomobject]@{
        abi = $values['ANDROID_ABI']
        platform = $values['ANDROID_PLATFORM']
        stl = $values['ANDROID_STL']
        buildType = $values['CMAKE_BUILD_TYPE']
        cxxCompiler = $compiler
        cmakeVersion = "$($values['CMAKE_CACHE_MAJOR_VERSION']).$($values['CMAKE_CACHE_MINOR_VERSION']).$($values['CMAKE_CACHE_PATCH_VERSION'])"
        cacheSha256 = (Get-NativeFileHash -Path $cachePath)
    }
}

function Get-NativeBuildDescription {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][string] $BuildDirectory,
        [Parameter(Mandatory)][string] $Sdk,
        [Parameter(Mandatory)][string] $NdkVersion
    )

    $config = Get-NativeBuildConfiguration -RepositoryRoot $RepositoryRoot -BuildDirectory $BuildDirectory -Sdk $Sdk -NdkVersion $NdkVersion
    if (!(Test-Path -LiteralPath $config.cxxCompiler -PathType Leaf)) { throw "Missing native build tool: $($config.cxxCompiler)" }
    $clangVersion = @(Invoke-NativeProcess -FilePath $config.cxxCompiler -Arguments @('--version'))
    $ndkProperties = Join-Path $Sdk "ndk/$NdkVersion/source.properties"
    if (!(Test-Path -LiteralPath $ndkProperties -PathType Leaf)) {
        throw "NDK source.properties is missing: $ndkProperties"
    }
    $ndkText = [IO.File]::ReadAllText($ndkProperties)
    if ($ndkText -notmatch '(?m)^Pkg\.Revision\s*=\s*([^\r\n]+)$') {
        throw 'Cannot determine NDK revision from source.properties'
    }
    $actualNdk = $matches[1].Trim()
    if ($actualNdk -ne $NdkVersion) {
        throw "NDK revision $actualNdk does not match requested $NdkVersion"
    }

    return [pscustomobject][ordered]@{
        abi = $config.abi
        platform = $config.platform
        stl = $config.stl
        buildType = $config.buildType
        ndkVersion = $actualNdk
        cmakeVersion = $config.cmakeVersion
        clangVersion = (@($clangVersion)[0]).ToString().Trim()
        cacheSha256 = $config.cacheSha256
    }
}

function Get-NativeElfMetadata {
    param(
        [Parameter(Mandatory)][string] $ReadElf,
        [Parameter(Mandatory)][string] $Elf
    )

    if (!(Test-Path -LiteralPath $ReadElf -PathType Leaf)) { throw "llvm-readelf is missing: $ReadElf" }
    if (!(Test-Path -LiteralPath $Elf -PathType Leaf)) { throw "ELF is missing: $Elf" }
    $headers = @(Invoke-NativeProcess -FilePath $ReadElf -Arguments @('-W', '-h', $Elf))
    $notes = @(Invoke-NativeProcess -FilePath $ReadElf -Arguments @('-W', '-n', $Elf))
    $sections = @(Invoke-NativeProcess -FilePath $ReadElf -Arguments @('-W', '-S', $Elf))
    $headerText = $headers -join "`n"
    $noteText = $notes -join "`n"
    $sectionText = $sections -join "`n"
    $architecture = if ($headerText -match '(?m)^\s*Machine:\s*(\S+)\s*$') { $matches[1] } else { $null }
    $buildId = if ($noteText -match '(?i)Build ID:\s*([0-9a-f]+)') { $matches[1].ToLowerInvariant() } else { $null }
    $hasDebugInfo = $sectionText -match '(?m)^\s*\[\s*\d+\]\s+\.debug_info(?:\s|$)'
    return [pscustomobject]@{
        architecture = $architecture
        buildId = $buildId
        hasDebugInfo = [bool]$hasDebugInfo
    }
}

function Assert-NativeElfIdentity {
    param(
        [Parameter(Mandatory)][object] $Metadata,
        [switch] $RequireDebugInfo
    )

    if ($Metadata.architecture -ne 'AArch64') {
        throw "Expected an AArch64 ELF, found: $($Metadata.architecture)"
    }
    if (!$Metadata.buildId -or $Metadata.buildId -notmatch '^[0-9a-f]+$') {
        throw 'ELF has no usable Build ID'
    }
    if ($RequireDebugInfo -and !$Metadata.hasDebugInfo) {
        throw 'Unstripped ELF lacks the .debug_info section'
    }
}

function Get-NativeElfFileDescription {
    param(
        [Parameter(Mandatory)][string] $Path,
        [Parameter(Mandatory)][object] $Metadata
    )

    return [pscustomobject][ordered]@{
        sha256 = (Get-NativeFileHash -Path $Path)
        buildId = $Metadata.buildId
    }
}

function Resolve-NativeZipEntryPath {
    param(
        [Parameter(Mandatory)][string] $Destination,
        [Parameter(Mandatory)][string] $EntryName
    )

    if (!$EntryName -or $EntryName.IndexOf([char]0) -ge 0) {
        throw 'ZIP contains an empty or invalid entry name'
    }
    $normalized = $EntryName.Replace('\', '/')
    if ($normalized.StartsWith('/') -or $normalized.Contains(':') -or $normalized -match '^[a-zA-Z]:' -or [IO.Path]::IsPathRooted($EntryName)) {
        throw "ZIP entry uses an absolute path: $EntryName"
    }
    $segments = $normalized.Split('/')
    if ($segments -contains '..' -or $segments -contains '.') {
        throw "ZIP entry contains path traversal: $EntryName"
    }
    $root = [IO.Path]::GetFullPath($Destination)
    $target = [IO.Path]::GetFullPath((Join-Path $root $normalized))
    $prefix = $root.TrimEnd([char[]]"\//") + [IO.Path]::DirectorySeparatorChar
    if (!$target.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "ZIP entry escapes the extraction directory: $EntryName"
    }
    return $target
}

function Expand-NativeArchiveSafely {
    param(
        [Parameter(Mandatory)][string] $ArchivePath,
        [Parameter(Mandatory)][string] $Destination
    )

    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    if (Test-Path -LiteralPath $Destination) {
        throw "Archive extraction destination already exists: $Destination"
    }
    [IO.Directory]::CreateDirectory($Destination) | Out-Null
    $created = $true
    try {
        $archive = [IO.Compression.ZipFile]::OpenRead($ArchivePath)
        try {
            $names = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
            foreach ($entry in $archive.Entries) {
                $target = Resolve-NativeZipEntryPath -Destination $Destination -EntryName $entry.FullName
                if ($entry.FullName.EndsWith('/') -or $entry.FullName.EndsWith('\')) {
                    [IO.Directory]::CreateDirectory($target) | Out-Null
                    continue
                }
                if (!$names.Add($entry.FullName.Replace('\', '/'))) {
                    throw "ZIP contains a duplicate entry: $($entry.FullName)"
                }
                [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($target)) | Out-Null
                [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $target, $false)
            }
        } finally {
            $archive.Dispose()
        }
    } catch {
        if ($created -and (Test-Path -LiteralPath $Destination)) {
            Remove-Item -LiteralPath $Destination -Recurse -Force
        }
        throw
    }
}

function New-NativeZipArchive {
    param(
        [Parameter(Mandatory)][string] $SourceDirectory,
        [Parameter(Mandatory)][string] $OutputPath
    )

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    if (Test-Path -LiteralPath $OutputPath) { throw "ZIP already exists: $OutputPath" }
    [IO.Compression.ZipFile]::CreateFromDirectory($SourceDirectory, $OutputPath)
}

function Assert-NativeArchiveMatchesDirectory {
    param(
        [Parameter(Mandatory)][string] $ArchivePath,
        [Parameter(Mandatory)][string] $SourceDirectory,
        [Parameter(Mandatory)][string] $WorkRoot
    )

    $check = Join-Path $WorkRoot ("archive-check-" + [guid]::NewGuid().ToString('N'))
    try {
        Expand-NativeArchiveSafely -ArchivePath $ArchivePath -Destination $check
        $expected = @(Get-ChildItem -LiteralPath $SourceDirectory -Recurse -File | ForEach-Object {
            Get-NativeRepositoryPath -RepositoryRoot $SourceDirectory -Path $_.FullName
        } | Sort-Object)
        $actual = @(Get-ChildItem -LiteralPath $check -Recurse -File | ForEach-Object {
            Get-NativeRepositoryPath -RepositoryRoot $check -Path $_.FullName
        } | Sort-Object)
        if (($expected -join "`n") -ne ($actual -join "`n")) {
            throw "Archive file list differs from its staging directory: $ArchivePath"
        }
        foreach ($relative in $expected) {
            $source = Resolve-NativeRepositoryPath -RepositoryRoot $SourceDirectory -RelativePath $relative
            $extracted = Resolve-NativeRepositoryPath -RepositoryRoot $check -RelativePath $relative
            $sourceHash = Get-NativeFileHash -Path $source
            $extractedHash = Get-NativeFileHash -Path $extracted
            if ($sourceHash -ne $extractedHash) { throw "Archive content differs for: $relative" }
        }
    } finally {
        if (Test-Path -LiteralPath $check) { Remove-Item -LiteralPath $check -Recurse -Force }
    }
}

function Read-NativeSymbolsDirectory {
    param(
        [Parameter(Mandatory)][string] $ExtractedRoot,
        [Parameter(Mandatory)][string] $ReadElf
    )

    $manifestPath = Join-Path $ExtractedRoot 'manifest.json'
    $elfPath = Join-Path $ExtractedRoot 'field-networkd'
    $sourceRoot = Join-Path $ExtractedRoot 'source'
    if (!(Test-Path -LiteralPath $manifestPath -PathType Leaf) -or
        !(Test-Path -LiteralPath $elfPath -PathType Leaf) -or
        !(Test-Path -LiteralPath $sourceRoot -PathType Container)) {
        throw 'Symbols archive lacks manifest.json, field-networkd, or source/'
    }
    $manifest = Read-NativeJson -Path $manifestPath
    if ($manifest.schemaVersion -ne 1 -or $manifest.module.name -ne 'field-networkd') {
        throw 'Unsupported symbols manifest schema or module'
    }
    if ($manifest.module.architecture -ne 'AArch64' -or !$manifest.module.hasDebugInfo) {
        throw 'Symbols manifest does not describe an AArch64 ELF with debug information'
    }
    if (!$manifest.module.buildId -or $manifest.module.buildId -notmatch '^[0-9a-f]+$') {
        throw 'Symbols manifest has no valid unstripped Build ID'
    }
    if (!$manifest.deployed.buildId -or $manifest.deployed.buildId -ne $manifest.module.buildId) {
        throw 'Symbols manifest deployed/unstripped Build IDs differ'
    }
    if (!$manifest.module.sha256 -or !$manifest.deployed.sha256 -or
        $manifest.module.sha256 -notmatch '^[0-9a-f]{64}$' -or
        $manifest.deployed.sha256 -notmatch '^[0-9a-f]{64}$' -or
        $manifest.module.sha256 -eq $manifest.deployed.sha256) {
        throw 'Symbols manifest must contain distinct deployed and unstripped SHA-256 values'
    }

    if ([string]::IsNullOrWhiteSpace([string]$manifest.git.commit)) { throw 'Symbols manifest has no Git commit' }
    foreach ($property in 'abi', 'platform', 'stl', 'buildType', 'ndkVersion', 'cmakeVersion', 'clangVersion') {
        if ([string]::IsNullOrWhiteSpace([string]$manifest.build.$property)) {
            throw "Symbols manifest lacks build.$property"
        }
    }

    $actualHash = Get-NativeFileHash -Path $elfPath
    if ($actualHash -ne $manifest.module.sha256) {
        throw 'Unstripped ELF SHA-256 does not match the symbols manifest'
    }
    $metadata = Get-NativeElfMetadata -ReadElf $ReadElf -Elf $elfPath
    Assert-NativeElfIdentity -Metadata $metadata -RequireDebugInfo
    if ($metadata.buildId -ne $manifest.module.buildId) {
        throw 'Unstripped ELF Build ID does not match the symbols manifest'
    }
    $expectedFiles = [Collections.Generic.HashSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
    [void]$expectedFiles.Add('manifest.json')
    [void]$expectedFiles.Add('field-networkd')
    foreach ($item in @($manifest.sources)) {
        if (!$item.path -or !$item.sha256) { throw 'Symbols manifest contains an invalid source entry' }
        $source = Resolve-NativeRepositoryPath -RepositoryRoot $sourceRoot -RelativePath $item.path
        if (!(Test-Path -LiteralPath $source -PathType Leaf)) { throw "Snapshot source is missing: $($item.path)" }
        $hash = Get-NativeFileHash -Path $source
        $size = (Get-Item -LiteralPath $source).Length
        if ($hash -ne $item.sha256 -or $size -ne $item.size) { throw "Snapshot source hash/size differs: $($item.path)" }
        [void]$expectedFiles.Add('source/' + ([string]$item.path).Replace('\', '/'))
    }
    $actualFiles = @(Get-ChildItem -LiteralPath $ExtractedRoot -Recurse -File | ForEach-Object {
        Get-NativeRepositoryPath -RepositoryRoot $ExtractedRoot -Path $_.FullName
    })
    if ($actualFiles.Count -ne $expectedFiles.Count) { throw 'Symbols archive file set differs from its manifest' }
    foreach ($relative in $actualFiles) {
        if (!$expectedFiles.Contains($relative)) { throw "Unexpected file in symbols archive: $relative" }
    }

    return [pscustomobject]@{
        Manifest = $manifest
        ElfPath = $elfPath
        SourceRoot = $sourceRoot
        Metadata = $metadata
    }
}

function Open-NativeSymbolsArchive {
    param(
        [Parameter(Mandatory)][string] $ArchivePath,
        [Parameter(Mandatory)][string] $ReadElf,
        [Parameter(Mandatory)][string] $WorkRoot
    )

    $root = Join-Path $WorkRoot ("symbols-check-" + [guid]::NewGuid().ToString('N'))
    try {
        Expand-NativeArchiveSafely -ArchivePath $ArchivePath -Destination $root
        $package = Read-NativeSymbolsDirectory -ExtractedRoot $root -ReadElf $ReadElf
        $package | Add-Member -NotePropertyName ExtractionRoot -NotePropertyValue $root
        return $package
    } catch {
        if (Test-Path -LiteralPath $root) { Remove-Item -LiteralPath $root -Recurse -Force }
        throw
    }
}

function New-NativeSymbolsArchive {
    param(
        [Parameter(Mandatory)][string] $RepositoryRoot,
        [Parameter(Mandatory)][object[]] $SourceSnapshot,
        [Parameter(Mandatory)][object] $GitState,
        [Parameter(Mandatory)][object] $BuildDescription,
        [Parameter(Mandatory)][string] $Version,
        [Parameter(Mandatory)][string] $Label,
        [Parameter(Mandatory)][bool] $Evaluation,
        [Parameter(Mandatory)][string] $UnstrippedElf,
        [Parameter(Mandatory)][string] $DeployedElf,
        [Parameter(Mandatory)][string] $ReadElf,
        [Parameter(Mandatory)][string] $OutputPath,
        [Parameter(Mandatory)][string] $WorkRoot
    )

    if (Test-Path -LiteralPath $OutputPath) { throw "Symbols ZIP already exists: $OutputPath" }
    [IO.Directory]::CreateDirectory($WorkRoot) | Out-Null
    $stage = Join-Path $WorkRoot ("symbols-stage-" + [guid]::NewGuid().ToString('N'))
    $archiveCreated = $false
    try {
        Assert-NativeSourceSnapshot -RepositoryRoot $RepositoryRoot -Expected $SourceSnapshot
        $unstrippedMetadata = Get-NativeElfMetadata -ReadElf $ReadElf -Elf $UnstrippedElf
        Assert-NativeElfIdentity -Metadata $unstrippedMetadata -RequireDebugInfo
        $deployedMetadata = Get-NativeElfMetadata -ReadElf $ReadElf -Elf $DeployedElf
        Assert-NativeElfIdentity -Metadata $deployedMetadata
        if ($unstrippedMetadata.buildId -ne $deployedMetadata.buildId) {
            throw 'Deployed and unstripped ELF Build IDs differ'
        }
        $unstrippedDescription = Get-NativeElfFileDescription -Path $UnstrippedElf -Metadata $unstrippedMetadata
        $deployedDescription = Get-NativeElfFileDescription -Path $DeployedElf -Metadata $deployedMetadata
        if ($unstrippedDescription.sha256 -eq $deployedDescription.sha256) {
            throw 'Deployed and unstripped ELF files unexpectedly have identical SHA-256 values'
        }

        $sourceStage = Join-Path $stage 'source'
        [IO.Directory]::CreateDirectory($sourceStage) | Out-Null
        Copy-NativeSourceSnapshot -RepositoryRoot $RepositoryRoot -Expected $SourceSnapshot -Destination $sourceStage
        Copy-Item -LiteralPath $UnstrippedElf -Destination (Join-Path $stage 'field-networkd')
        $manifest = [ordered]@{
            schemaVersion = 1
            release = [ordered]@{
                version = $Version
                label = $Label
                evaluation = $Evaluation
            }
            build = [ordered]@{
                abi = $BuildDescription.abi
                platform = $BuildDescription.platform
                stl = $BuildDescription.stl
                buildType = $BuildDescription.buildType
                ndkVersion = $BuildDescription.ndkVersion
                cmakeVersion = $BuildDescription.cmakeVersion
                clangVersion = $BuildDescription.clangVersion
            }
            git = [ordered]@{
                commit = $GitState.commit
                dirty = [bool]$GitState.dirty
                relevantStatus = @($GitState.relevantStatus)
            }
            module = [ordered]@{
                name = 'field-networkd'
                architecture = $unstrippedMetadata.architecture
                buildId = $unstrippedMetadata.buildId
                hasDebugInfo = $unstrippedMetadata.hasDebugInfo
                sha256 = $unstrippedDescription.sha256
            }
            deployed = $deployedDescription
            sources = @($SourceSnapshot)
        }
        Write-NativeJson -Value $manifest -Path (Join-Path $stage 'manifest.json') -CreateNew
        New-NativeZipArchive -SourceDirectory $stage -OutputPath $OutputPath
        $archiveCreated = $true
        Assert-NativeArchiveMatchesDirectory -ArchivePath $OutputPath -SourceDirectory $stage -WorkRoot $WorkRoot
        $opened = Open-NativeSymbolsArchive -ArchivePath $OutputPath -ReadElf $ReadElf -WorkRoot $WorkRoot
        try {
            if ($opened.Manifest.module.sha256 -ne $unstrippedDescription.sha256) {
                throw 'Symbols archive verification returned a different ELF identity'
            }
        } finally {
            Remove-Item -LiteralPath $opened.ExtractionRoot -Recurse -Force
        }
        Assert-NativeSourceSnapshot -RepositoryRoot $RepositoryRoot -Expected $SourceSnapshot
    } catch {
        if ($archiveCreated -and (Test-Path -LiteralPath $OutputPath)) {
            Remove-Item -LiteralPath $OutputPath -Force
        }
        throw
    } finally {
        if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Recurse -Force }
    }
}

function Assert-NativeReleaseDestinationsAvailable {
    param(
        [Parameter(Mandatory)][string] $DeploymentDestination,
        [Parameter(Mandatory)][string] $SymbolsDestination
    )
    foreach ($destination in @($DeploymentDestination, $SymbolsDestination)) {
        if (Test-Path -LiteralPath $destination) { throw "Release destination already exists: $destination" }
    }
}

function Publish-NativeReleasePair {
    param(
        [Parameter(Mandatory)][string] $StagedDeploymentArchive,
        [Parameter(Mandatory)][string] $StagedSymbolsArchive,
        [Parameter(Mandatory)][string] $DeploymentDestination,
        [Parameter(Mandatory)][string] $SymbolsDestination
    )

    Assert-NativeReleaseDestinationsAvailable -DeploymentDestination $DeploymentDestination -SymbolsDestination $SymbolsDestination
    $deploymentHash = Get-NativeFileHash -Path $StagedDeploymentArchive
    $deploymentPublished = $false
    try {
        [IO.File]::Move($StagedDeploymentArchive, $DeploymentDestination)
        $deploymentPublished = $true
        [IO.File]::Move($StagedSymbolsArchive, $SymbolsDestination)
    } catch {
        $publicationError = $_.Exception.Message
        if ($deploymentPublished) {
            try {
                if (Test-Path -LiteralPath $DeploymentDestination) {
                    if ((Get-NativeFileHash -Path $DeploymentDestination) -ne $deploymentHash) {
                        throw 'The first output changed before rollback; refusing to delete it.'
                    }
                    [IO.File]::Delete($DeploymentDestination)
                }
            } catch {
                throw "Release publication failed ($publicationError); cleanup also failed, so a partial pair may remain at $DeploymentDestination. $($_.Exception.Message)"
            }
        }
        throw "Release publication failed; the newly owned deployment output was cleaned up. $publicationError"
    }
}

function Resolve-NativeSnapshotSource {
    param(
        [Parameter(Mandatory)][object] $Manifest,
        [Parameter(Mandatory)][string] $SourceRoot,
        [Parameter(Mandatory)][string] $SymbolizerLocation
    )

    if ($SymbolizerLocation -notmatch '^(?<path>.+?):(?<line>[1-9][0-9]*)(?::(?<column>[0-9]+))?$') {
        return $null
    }
    $reported = $matches['path'].Replace('\', '/')
    $lineNumber = [int]$matches['line']
    $columnNumber = if ($matches['column']) { [int]$matches['column'] } else { $null }
    $best = $null
    $ambiguous = $false
    foreach ($item in @($Manifest.sources)) {
        $suffix = '/' + $item.path
        if ($reported.Equals($item.path, [StringComparison]::OrdinalIgnoreCase) -or
            $reported.EndsWith($suffix, [StringComparison]::OrdinalIgnoreCase)) {
            if ($null -ne $best -and $best.path.Length -eq $item.path.Length) {
                $ambiguous = $true
            } elseif ($null -eq $best -or $item.path.Length -gt $best.path.Length) {
                $best = $item
                $ambiguous = $false
            }
        }
    }
    if ($null -eq $best -or $ambiguous) { return $null }
    $snapshotPath = Resolve-NativeRepositoryPath -RepositoryRoot $SourceRoot -RelativePath $best.path
    return [pscustomobject]@{
        RepositoryPath = $best.path
        Path = $snapshotPath
        Line = $lineNumber
        Column = $columnNumber
    }
}

Export-ModuleMember -Function @(
    'Get-NativeFileHash',
    'Invoke-NativeProcess',
    'Write-NativeJson',
    'Read-NativeJson',
    'Get-NativeRepositoryPath',
    'Resolve-NativeRepositoryPath',
    'Get-NativeSourceFiles',
    'New-NativeSourceSnapshot',
    'Assert-NativeSourceSnapshot',
    'Copy-NativeSourceSnapshot',
    'Get-NativeGitState',
    'Assert-NativeGitState',
    'Get-NativeBuildConfiguration',
    'Get-NativeBuildDescription',
    'Get-NativeElfMetadata',
    'Assert-NativeElfIdentity',
    'Expand-NativeArchiveSafely',
    'New-NativeZipArchive',
    'Assert-NativeArchiveMatchesDirectory',
    'Read-NativeSymbolsDirectory',
    'Open-NativeSymbolsArchive',
    'New-NativeSymbolsArchive',
    'Assert-NativeReleaseDestinationsAvailable',
    'Publish-NativeReleasePair',
    'Resolve-NativeSnapshotSource'
)
