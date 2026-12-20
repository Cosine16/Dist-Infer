[CmdletBinding()]
param(
    [string] $TestRoot,
    [switch] $KeepTestRoot
)

$ErrorActionPreference = 'Stop'
$repo = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../../../../..'))
if (!$TestRoot) {
    $TestRoot = Join-Path $repo ("out/kimi-native-diagnostics/ps-tests-" + [guid]::NewGuid().ToString('N'))
}
$root = [IO.Path]::GetFullPath($TestRoot)
if (Test-Path -LiteralPath $root) { throw "Test root already exists: $root" }
[IO.Directory]::CreateDirectory($root) | Out-Null
Import-Module (Join-Path $PSScriptRoot '../NativeRelease.psm1') -Force
$utf8 = [Text.UTF8Encoding]::new($false)
$script:testCount = 0
$script:assertionCount = 0

function Write-FixtureText {
    param([string] $Path, [string] $Text)
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($Path)) | Out-Null
    [IO.File]::WriteAllText($Path, $Text, $utf8)
}

function Assert-True {
    param([bool] $Condition, [string] $Message)
    if (!$Condition) { throw "Assertion failed: $Message" }
    $script:assertionCount++
}

function Assert-Throws {
    param([scriptblock] $Action, [string] $Message, [string] $Contains)
    $caught = $null
    try { & $Action } catch { $caught = $_ }
    if (!$caught) { throw "Assertion failed (expected an error): $Message" }
    if ($Contains -and $caught.Exception.Message -notlike "*$Contains*") {
        throw "Assertion failed ($Message): error '$($caught.Exception.Message)' does not contain '$Contains'"
    }
    $script:assertionCount++
}

function Invoke-Test {
    param([string] $Name, [scriptblock] $Body)
    & $Body
    $script:testCount++
    Write-Output "PASS: $Name"
}

function New-FixtureRepository {
    param([string] $Path)
    $files = [ordered]@{
        'node-serv/AIoT-rk3566/field-network/native/CMakeLists.txt' = "# fixture CMake`n"
        'node-serv/AIoT-rk3566/field-network/android/build.ps1' = "# fixture APK build`n"
        'node-serv/AIoT-rk3566/field-network/native/cmake/Options.cmake' = "# fixture options`n"
        'node-serv/AIoT-rk3566/field-network/native/src/main.cpp' = "int main() { return 0; }`n"
        'node-serv/AIoT-rk3566/field-network/native/tests/tests.cpp' = "int main() { return 0; }`n"
        'node-serv/AIoT-rk3566/field-network/deploy/Build-Native.ps1' = "# fixture build`n"
        'node-serv/AIoT-rk3566/field-network/deploy/Build-Release.ps1' = "# fixture release`n"
        'node-serv/AIoT-rk3566/field-network/deploy/NativeBuildReceipt.ps1' = "# fixture receipt`n"
        'node-serv/AIoT-rk3566/field-network/deploy/NativeRelease.psm1' = "# fixture helpers`n"
        'node-serv/AIoT-rk3566/field-network/deploy/Resolve-NativeCrash.ps1' = "# fixture resolver`n"
    }
    foreach ($entry in $files.GetEnumerator()) {
        Write-FixtureText -Path (Join-Path $Path $entry.Key) -Text $entry.Value
    }
    Write-FixtureText -Path (Join-Path $Path 'node-serv/AIoT-rk3566/field-network/deploy/credentials.txt') -Text 'must not be captured'
    Write-FixtureText -Path (Join-Path $Path 'node-serv/AIoT-rk3566/field-network/native/runtime-state.json') -Text 'must not be captured'
    Write-FixtureText -Path (Join-Path $Path 'docs/unrelated.md') -Text 'must not be captured'
}

function New-FixtureElf {
    param([string] $Path, [string] $Bytes, [string] $BuildId, [bool] $DebugInfo)
    Write-FixtureText -Path $Path -Text $Bytes
    if ($null -ne $BuildId) { Write-FixtureText -Path "$Path.buildid" -Text ($BuildId + "`n") }
    if ($DebugInfo) { Write-FixtureText -Path "$Path.debug_info" -Text "present`n" }
}

function New-TestSymbolsArchive {
    param(
        [string] $FixtureRepository,
        [string] $OutputPath,
        [string] $ReadElf,
        [string] $Unstripped,
        [string] $Deployed
    )
    $snapshot = @(New-NativeSourceSnapshot -RepositoryRoot $FixtureRepository)
    $build = [pscustomobject]@{
        abi = 'arm64-v8a'
        platform = 'android-30'
        stl = 'c++_static'
        buildType = 'RelWithDebInfo'
        ndkVersion = '28.2.13676358'
        cmakeVersion = '3.22.1'
        clangVersion = 'fixture clang 19'
    }
    $git = [pscustomobject]@{
        commit = '0123456789abcdef'
        dirty = $true
        relevantStatus = @(' M node-serv/AIoT-rk3566/field-network/native/src/main.cpp')
    }
    New-NativeSymbolsArchive -RepositoryRoot $FixtureRepository -SourceSnapshot $snapshot -GitState $git `
        -BuildDescription $build -Version 'v1.2.3-rc.1' -Label 'v1.2.3-rc.1-evaluation' -Evaluation $true `
        -UnstrippedElf $Unstripped -DeployedElf $Deployed -ReadElf $ReadElf -OutputPath $OutputPath `
        -WorkRoot (Join-Path $root 'package-work')
    return $snapshot
}

function New-ZipWithEntry {
    param([string] $Path, [string] $EntryName)
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $stream = [IO.File]::Open($Path, [IO.FileMode]::CreateNew)
    $archive = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Create)
    try {
        $entry = $archive.CreateEntry($EntryName)
        $writer = [IO.StreamWriter]::new($entry.Open(), $utf8)
        try { $writer.Write('fixture') } finally { $writer.Dispose() }
    } finally {
        $archive.Dispose()
        $stream.Dispose()
    }
}

$tools = Join-Path $root 'tools with spaces'
$readElf = Join-Path $tools 'fake-readelf.cmd'
$symbolizer = Join-Path $tools 'fake-symbolizer.cmd'
Write-FixtureText -Path $readElf -Text @'
@echo off
setlocal EnableDelayedExpansion
set "MODE=%~1"
set "ELF=%~2"
if "%~1"=="-W" (
  set "MODE=%~2"
  set "ELF=%~3"
)
if /i "%MODE%"=="-h" (
  echo   Machine: AArch64
  exit /b 0
)
if /i "%MODE%"=="-n" (
  if exist "%ELF%.buildid" (
    set /p BUILD_ID=<"%ELF%.buildid"
    echo Build ID: !BUILD_ID!
  ) else if defined FAKE_ELF_BUILD_ID (
    echo Build ID: !FAKE_ELF_BUILD_ID!
  )
  exit /b 0
)
if /i "%MODE%"=="-S" (
  if exist "%ELF%.debug_info" (
    echo   [ 1] .debug_info PROGBITS 0000000000000000 000000 000001 00 0 0 1
  ) else if defined FAKE_ELF_DEBUG_INFO (
    echo   [ 1] .debug_info PROGBITS 0000000000000000 000000 000001 00 0 0 1
  )
  exit /b 0
)
exit /b 2
'@
Write-FixtureText -Path $symbolizer -Text @'
@echo off
setlocal EnableDelayedExpansion
set "ADDRESS="
:collect
if "%~1"=="" goto run
set "ADDRESS=%~1"
shift
goto collect
:run
if defined FAKE_SYMBOLIZER_LOG (>>"%FAKE_SYMBOLIZER_LOG%" echo !ADDRESS!)
if /i "!ADDRESS!"=="0x0000000000001234" (
  echo deterministic_crash
  echo D:/old checkout/node-serv/AIoT-rk3566/field-network/native/src/main.cpp:42:7
  exit /b 0
)
echo ??
echo ??:0:0
exit /b 0
'@

$fixture = Join-Path $root 'fixture repository'
New-FixtureRepository -Path $fixture
$unstripped = Join-Path $root 'unstripped field-networkd'
$deployed = Join-Path $root 'deployed field-networkd'
New-FixtureElf -Path $unstripped -Bytes "unstripped ELF fixture`n" -BuildId 'abc123def456' -DebugInfo $true
New-FixtureElf -Path $deployed -Bytes "stripped ELF fixture`n" -BuildId 'abc123def456' -DebugInfo $false
$symbols = Join-Path $root 'field-network-symbols.zip'
$sourceSnapshot = $null
$env:FAKE_SYMBOLIZER_LOG = Join-Path $root 'symbolizer-invocations.txt'
$env:FAKE_ELF_BUILD_ID = 'abc123def456'
$env:FAKE_ELF_DEBUG_INFO = '1'

try {
    Invoke-Test 'symbols ZIP contains verified ELF identity and allowlisted source bytes' {
        $script:sourceSnapshot = New-TestSymbolsArchive -FixtureRepository $fixture -OutputPath $symbols `
            -ReadElf $readElf -Unstripped $unstripped -Deployed $deployed
        Assert-True -Condition (Test-Path -LiteralPath $symbols -PathType Leaf) -Message 'symbols ZIP was created'
        $opened = Open-NativeSymbolsArchive -ArchivePath $symbols -ReadElf $readElf -WorkRoot $root
        try {
            Assert-True -Condition ($opened.Manifest.module.buildId -eq 'abc123def456') -Message 'Build ID round-trip'
            Assert-True -Condition ($opened.Manifest.release.version -ceq 'v1.2.3-rc.1') -Message 'full prerelease tag round-trip'
            Assert-True -Condition ($opened.Manifest.release.label -ceq 'v1.2.3-rc.1-evaluation') -Message 'evaluation label round-trip'
            Assert-True -Condition ($opened.Manifest.release.evaluation -eq $true) -Message 'evaluation marker round-trip'
            Assert-True -Condition ($opened.Manifest.module.sha256 -ne $opened.Manifest.deployed.sha256) -Message 'ELF hashes differ'
            $paths = @($opened.Manifest.sources | ForEach-Object { $_.path })
            Assert-True -Condition ($paths -contains 'node-serv/AIoT-rk3566/field-network/native/src/main.cpp') -Message 'native source captured'
            Assert-True -Condition (!($paths -match 'credentials|runtime-state|unrelated')) -Message 'excluded files were not captured'
        } finally {
            Remove-Item -LiteralPath $opened.ExtractionRoot -Recurse -Force
        }
    }

    $tombstone = Join-Path $root 'tombstone.txt'
    Write-FixtureText -Path $tombstone -Text @'
*** *** *** *** *** *** *** *** *** *** *** *** *** *** *** ***
backtrace:
    #00 pc 0000000000001234  /data/vendor/field-network/bin/field-networkd (BuildId: abc123def456)
    #01 pc 0000000000005678  /system/lib64/libc.so (BuildId: deadbeef)
'@
    $positiveReport = Join-Path $root 'positive report'

    Invoke-Test 'resolver symbolizes only target PCs and persists the matching source snapshot' {
        $null = & (Join-Path $PSScriptRoot '../Resolve-NativeCrash.ps1') -Tombstone $tombstone -SymbolsArchive $symbols `
            -OutputDirectory $positiveReport -ReadElfPath $readElf -SymbolizerPath $symbolizer
        $report = Read-NativeJson -Path (Join-Path $positiveReport 'report.json')
        $target = @($report.frames | Where-Object { $_.target })[0]
        $system = @($report.frames | Where-Object { !$_.target })[0]
        Assert-True -Condition ($target.function -eq 'deterministic_crash') -Message 'decoded function'
        Assert-True -Condition ($target.sourceLine -eq 42) -Message 'decoded source line'
        Assert-True -Condition ($target.sourceRepositoryPath -eq 'node-serv/AIoT-rk3566/field-network/native/src/main.cpp') -Message 'snapshot repository path'
        Assert-True -Condition (Test-Path -LiteralPath $target.sourceSnapshotPath -PathType Leaf) -Message 'reported source path exists'
        Assert-True -Condition ($target.sourceSnapshotPath.StartsWith($positiveReport, [StringComparison]::OrdinalIgnoreCase)) -Message 'source path is under controlled output'
        Assert-True -Condition ($system.status -eq 'other-module' -and !$system.function) -Message 'system frame retained without target symbolization'
        $logLines = @([IO.File]::ReadAllLines($env:FAKE_SYMBOLIZER_LOG) | Where-Object { $_ })
        Assert-True -Condition ($logLines.Count -eq 1 -and $logLines[0].Trim() -eq '0x0000000000001234') -Message 'only target PC passed to symbolizer'
    }

    Invoke-Test 'resolver rejects Build ID mismatch before symbolization and never overwrites a report' {
        $mismatch = Join-Path $root 'mismatch.txt'
        Write-FixtureText -Path $mismatch -Text "#00 pc 0000000000001234 /data/field-networkd (BuildId: ffffffff)`n"
        Remove-Item -LiteralPath $env:FAKE_SYMBOLIZER_LOG -Force
        Assert-Throws -Message 'mismatch rejected' -Contains 'does not match' -Action {
            & (Join-Path $PSScriptRoot '../Resolve-NativeCrash.ps1') -Tombstone $mismatch -SymbolsArchive $symbols `
                -OutputDirectory (Join-Path $root 'mismatch-report') -ReadElfPath $readElf -SymbolizerPath $symbolizer
        }
        Assert-True -Condition (!(Test-Path -LiteralPath $env:FAKE_SYMBOLIZER_LOG)) -Message 'symbolizer not invoked for mismatch'
        $reportPath = Join-Path $positiveReport 'report.json'
        $before = (Get-NativeFileHash -Path $reportPath)
        Assert-Throws -Message 'existing report destination rejected' -Contains 'already exists' -Action {
            & (Join-Path $PSScriptRoot '../Resolve-NativeCrash.ps1') -Tombstone $tombstone -SymbolsArchive $symbols `
                -OutputDirectory $positiveReport -ReadElfPath $readElf -SymbolizerPath $symbolizer
        }
        Assert-True -Condition ((Get-NativeFileHash -Path $reportPath) -eq $before) -Message 'existing report unchanged'
    }

    Invoke-Test 'resolver fails closed when the target frame has no Build ID' {
        $missing = Join-Path $root 'missing-id.txt'
        Write-FixtureText -Path $missing -Text "#00 pc 0000000000001234 /data/field-networkd`n"
        Assert-Throws -Message 'missing tombstone Build ID rejected' -Contains 'Build ID' -Action {
            & (Join-Path $PSScriptRoot '../Resolve-NativeCrash.ps1') -Tombstone $missing -SymbolsArchive $symbols `
                -OutputDirectory (Join-Path $root 'missing-id-report') -ReadElfPath $readElf -SymbolizerPath $symbolizer
        }
        $noElfId = Join-Path $root 'elf-without-id'
        New-FixtureElf -Path $noElfId -Bytes "no ID fixture`n" -BuildId $null -DebugInfo $true
        Remove-Item Env:FAKE_ELF_BUILD_ID -ErrorAction SilentlyContinue
        try {
            Assert-Throws -Message 'missing ELF Build ID rejected' -Contains 'no usable Build ID' -Action {
                New-TestSymbolsArchive -FixtureRepository $fixture -OutputPath (Join-Path $root 'bad-symbols.zip') `
                    -ReadElf $readElf -Unstripped $noElfId -Deployed $deployed
            }
        } finally {
            $env:FAKE_ELF_BUILD_ID = 'abc123def456'
        }
        Assert-True -Condition (!(Test-Path -LiteralPath (Join-Path $root 'bad-symbols.zip'))) -Message 'invalid symbols ZIP not published'
    }

    Invoke-Test 'source provenance rejects content mutation and file-set mutation' {
        $mutable = Join-Path $root 'mutable repository'
        New-FixtureRepository -Path $mutable
        $snapshot = @(New-NativeSourceSnapshot -RepositoryRoot $mutable)
        $source = Join-Path $mutable 'node-serv/AIoT-rk3566/field-network/native/src/main.cpp'
        [IO.File]::AppendAllText($source, "// mutation`n", $utf8)
        Assert-Throws -Message 'content mutation rejected' -Contains 'Native input changed' -Action {
            Assert-NativeSourceSnapshot -RepositoryRoot $mutable -Expected $snapshot
        }
        $snapshot = @(New-NativeSourceSnapshot -RepositoryRoot $mutable)
        Write-FixtureText -Path (Join-Path $mutable 'node-serv/AIoT-rk3566/field-network/native/src/added.cpp') -Text "int added;`n"
        Assert-Throws -Message 'file-set mutation rejected' -Contains 'Native input set changed' -Action {
            Assert-NativeSourceSnapshot -RepositoryRoot $mutable -Expected $snapshot
        }
    }

    Invoke-Test 'IDE receipt captures provenance and refuses silent overwrite' {
        $receiptPath = Join-Path $root 'ide build receipt.json'
        $ideBuild = Join-Path $root 'ide build directory'
        $fakeSdk = Join-Path $root 'fake sdk'
        $receiptScript = Join-Path $PSScriptRoot '../NativeBuildReceipt.ps1'
        $null = & $receiptScript -Start -BuildDirectory $ideBuild -Receipt $receiptPath -Sdk $fakeSdk
        $captured = Read-NativeJson -Path $receiptPath
        Assert-True -Condition ($captured.state -eq 'captured' -and @($captured.sources).Count -gt 0) -Message 'receipt captured source inputs'
        Assert-True -Condition ($captured.buildDirectory -eq [IO.Path]::GetFullPath($ideBuild)) -Message 'receipt bound to the IDE build directory'
        $before = (Get-FileHash -LiteralPath $receiptPath -Algorithm SHA256).Hash
        Assert-Throws -Message 'duplicate receipt capture rejected' -Contains 'already exists' -Action {
            & $receiptScript -Start -BuildDirectory $ideBuild -Receipt $receiptPath -Sdk $fakeSdk
        }
        Assert-True -Condition ((Get-FileHash -LiteralPath $receiptPath -Algorithm SHA256).Hash -eq $before) -Message 'existing receipt unchanged'
    }

    Invoke-Test 'ZIP extraction rejects traversal, absolute, drive, and backslash paths' {
        $names = @('../escape.txt', 'C:/escape.txt', '/absolute.txt', '..\escape.txt', 'nested/file.txt:stream')
        for ($index = 0; $index -lt $names.Count; $index++) {
            $zip = Join-Path $root "malicious-$index.zip"
            New-ZipWithEntry -Path $zip -EntryName $names[$index]
            Assert-Throws -Message "malicious ZIP entry $($names[$index]) rejected" -Action {
                Expand-NativeArchiveSafely -ArchivePath $zip -Destination (Join-Path $root "malicious-output-$index")
            }
        }
        Assert-True -Condition (!(Test-Path -LiteralPath (Join-Path $root 'escape.txt'))) -Message 'no traversal output created'
    }

    Invoke-Test 'paired publication rejects either preexisting version without changing it' {
        foreach ($existingKind in @('deployment', 'symbols')) {
            $case = Join-Path $root "duplicate-$existingKind"
            [IO.Directory]::CreateDirectory($case) | Out-Null
            $stagedDeployment = Join-Path $case 'staged-deployment.zip'
            $stagedSymbols = Join-Path $case 'staged-symbols.zip'
            $deployment = Join-Path $case 'deployment.zip'
            $symbolsDestination = Join-Path $case 'symbols.zip'
            Write-FixtureText -Path $stagedDeployment -Text 'new deployment'
            Write-FixtureText -Path $stagedSymbols -Text 'new symbols'
            $existing = if ($existingKind -eq 'deployment') { $deployment } else { $symbolsDestination }
            Write-FixtureText -Path $existing -Text 'preexisting release'
            $before = (Get-NativeFileHash -Path $existing)
            Assert-Throws -Message "$existingKind duplicate rejected" -Contains 'already exists' -Action {
                Publish-NativeReleasePair -StagedDeploymentArchive $stagedDeployment -StagedSymbolsArchive $stagedSymbols `
                    -DeploymentDestination $deployment -SymbolsDestination $symbolsDestination
            }
            Assert-True -Condition ((Get-NativeFileHash -Path $existing) -eq $before) -Message 'preexisting output unchanged'
            Assert-True -Condition ((Test-Path -LiteralPath $stagedDeployment) -and (Test-Path -LiteralPath $stagedSymbols)) -Message 'staged inputs not consumed on duplicate rejection'
        }
    }

    Invoke-Test 'second-publication failure removes only the newly owned first output' {
        $case = Join-Path $root 'partial-publication'
        [IO.Directory]::CreateDirectory($case) | Out-Null
        $stagedDeployment = Join-Path $case 'staged-deployment.zip'
        $stagedSymbols = Join-Path $case 'staged-symbols.zip'
        $deployment = Join-Path $case 'deployment.zip'
        $blocker = Join-Path $case 'not-a-directory'
        $symbolsDestination = Join-Path $blocker 'symbols.zip'
        Write-FixtureText -Path $stagedDeployment -Text 'new deployment'
        Write-FixtureText -Path $stagedSymbols -Text 'new symbols'
        Write-FixtureText -Path $blocker -Text 'preexisting blocker'
        $blockerHash = (Get-NativeFileHash -Path $blocker)
        Assert-Throws -Message 'second publication fails' -Contains 'cleaned up' -Action {
            Publish-NativeReleasePair -StagedDeploymentArchive $stagedDeployment -StagedSymbolsArchive $stagedSymbols `
                -DeploymentDestination $deployment -SymbolsDestination $symbolsDestination
        }
        Assert-True -Condition (!(Test-Path -LiteralPath $deployment)) -Message 'newly owned first output removed'
        Assert-True -Condition ((Get-NativeFileHash -Path $blocker) -eq $blockerHash) -Message 'preexisting blocker never removed'
        Assert-True -Condition (Test-Path -LiteralPath $stagedSymbols -PathType Leaf) -Message 'unpublished symbols staging file retained for diagnosis'
    }

    Write-Output "PASS: $script:testCount tests, $script:assertionCount assertions"
} finally {
    Remove-Item Env:FAKE_SYMBOLIZER_LOG -ErrorAction SilentlyContinue
    Remove-Item Env:FAKE_ELF_BUILD_ID -ErrorAction SilentlyContinue
    Remove-Item Env:FAKE_ELF_DEBUG_INFO -ErrorAction SilentlyContinue
    if (!$KeepTestRoot -and (Test-Path -LiteralPath $root)) {
        Remove-Item -LiteralPath $root -Recurse -Force
    } elseif (Test-Path -LiteralPath $root) {
        Write-Output "Test artifacts retained at: $root"
    }
}
