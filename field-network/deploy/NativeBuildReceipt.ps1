[CmdletBinding(DefaultParameterSetName = 'Start')]
param(
    [Parameter(Mandatory, ParameterSetName = 'Start')][switch] $Start,
    [Parameter(Mandatory, ParameterSetName = 'Seal')][switch] $Seal,
    [Parameter(Mandatory)][string] $BuildDirectory,
    [Parameter(Mandatory)][string] $Receipt,
    [Parameter(Mandatory)][string] $Sdk,
    [string] $NdkVersion = '28.2.13676358'
)

$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'NativeRelease.psm1') -Force
$repo = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$buildFull = [IO.Path]::GetFullPath($BuildDirectory)
$sdkFull = [IO.Path]::GetFullPath($Sdk)
$receiptFull = [IO.Path]::GetFullPath($Receipt)

if ($Start) {
    if (Test-Path -LiteralPath $receiptFull) { throw "Build receipt already exists: $receiptFull" }
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($receiptFull)) | Out-Null
    $value = [ordered]@{
        schemaVersion = 1
        state = 'captured'
        repositoryRoot = $repo
        buildDirectory = $buildFull
        sdk = $sdkFull
        ndkVersion = $NdkVersion
        capturedUtc = [DateTime]::UtcNow.ToString('o')
        git = Get-NativeGitState -RepositoryRoot $repo
        sources = @(New-NativeSourceSnapshot -RepositoryRoot $repo)
    }
    Write-NativeJson -Value $value -Path $receiptFull -CreateNew
    Write-Output "Captured native inputs. Build field-networkd with IDE CMake Tools, then seal this receipt with -Seal: $receiptFull"
    return
}

if (!(Test-Path -LiteralPath $receiptFull -PathType Leaf)) {
    throw "Build receipt is missing: $receiptFull"
}
$value = Read-NativeJson -Path $receiptFull
if ($value.schemaVersion -ne 1 -or $value.state -ne 'captured') {
    throw 'Build receipt is not in the captured state'
}
if ([IO.Path]::GetFullPath($value.repositoryRoot) -ne $repo -or
    [IO.Path]::GetFullPath($value.buildDirectory) -ne $buildFull -or
    [IO.Path]::GetFullPath($value.sdk) -ne $sdkFull -or
    $value.ndkVersion -ne $NdkVersion) {
    throw 'Build receipt repository, build directory, SDK, or NDK does not match this invocation'
}

# -Seal is the caller's explicit assertion that the IDE native build completed.
Assert-NativeSourceSnapshot -RepositoryRoot $repo -Expected @($value.sources)
Assert-NativeGitState -RepositoryRoot $repo -Expected $value.git
$elf = Join-Path $buildFull 'field-networkd'
$readElf = Join-Path $sdkFull "ndk/$NdkVersion/toolchains/llvm/prebuilt/windows-x86_64/bin/llvm-readelf.exe"
$metadata = Get-NativeElfMetadata -ReadElf $readElf -Elf $elf
Assert-NativeElfIdentity -Metadata $metadata -RequireDebugInfo
$build = Get-NativeBuildDescription -RepositoryRoot $repo -BuildDirectory $buildFull -Sdk $sdkFull -NdkVersion $NdkVersion
$value | Add-Member -NotePropertyName state -NotePropertyValue 'sealed' -Force
$value | Add-Member -NotePropertyName buildCompleted -NotePropertyValue $true -Force
$value | Add-Member -NotePropertyName sealedUtc -NotePropertyValue ([DateTime]::UtcNow.ToString('o')) -Force
$value | Add-Member -NotePropertyName build -NotePropertyValue $build -Force
$value | Add-Member -NotePropertyName elf -NotePropertyValue ([ordered]@{
    sha256 = (Get-NativeFileHash -Path $elf)
    architecture = $metadata.architecture
    buildId = $metadata.buildId
    hasDebugInfo = $metadata.hasDebugInfo
}) -Force
Write-NativeJson -Value $value -Path $receiptFull
Write-Output "Sealed IDE-built native artifact: $elf"
