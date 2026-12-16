<#
.SYNOPSIS
Signs and verifies the field network APK.
.DESCRIPTION
Uses a Gradle release APK or assembles it with the project Wrapper when called directly.
.PARAMETER Sdk
Android SDK with platform 33 and Build Tools 36.0.0.
.PARAMETER Jdk
JDK root for Gradle and signing tools.
.PARAMETER OutputApk
Destination for the signed APK.
.PARAMETER Keystore
Signing keystore. Omit for an ephemeral evaluation key.
.PARAMETER Alias
Signing key alias.
.PARAMETER WorkDirectory
Existing parent directory for temporary signing files.
.PARAMETER UnsignedApk
Unsigned Gradle release APK. Supplying this avoids a nested Gradle build.
.EXAMPLE
./android/build.ps1 -Sdk $sdk -Jdk $jdk -OutputApk ./build/fieldnet.apk
.OUTPUTS
Signed APK and SHA256 digest.
.NOTES
Replaces the output file. Does not install on a device.
#>
param(
    [Parameter(Mandatory)][string]$Sdk,
    [Parameter(Mandatory)][string]$Jdk,
    [Parameter(Mandatory)][string]$OutputApk,
    [string]$UnsignedApk,
    [string]$Keystore,
    [string]$Alias = 'fieldnet',
    [string]$WorkDirectory = [IO.Path]::GetTempPath()
)
$ErrorActionPreference = 'Stop'
$env:JAVA_HOME = $Jdk
$workRoot = (Resolve-Path -LiteralPath $WorkDirectory).Path
$build = Join-Path $workRoot ("fieldnet-" + [guid]::NewGuid())
$bt = Join-Path $Sdk 'build-tools/36.0.0'
$bin = Join-Path $Jdk 'bin'
$output = [IO.Path]::GetFullPath($OutputApk)
function Run([string]$exe, [string[]]$a) {
    & $exe @a
    if ($LASTEXITCODE -ne 0) { throw "$exe returned $LASTEXITCODE" }
}
New-Item -ItemType Directory -Path $build | Out-Null
try {
    if (!$UnsignedApk) {
        $root = (Resolve-Path "$PSScriptRoot/../..").Path
        $env:ANDROID_HOME = (Resolve-Path -LiteralPath $Sdk).Path
        Run "$root/gradlew.bat" @('-p', $root, ':field-network:android:assembleRelease')
        $UnsignedApk = "$PSScriptRoot/build/outputs/apk/release/android-release-unsigned.apk"
    }
    $aligned = (Resolve-Path -LiteralPath $UnsignedApk).Path
    if (!$Keystore) {
        $Keystore = Join-Path $build 'ephemeral.p12'
        $env:FIELDNET_EPHEMERAL_PASS = [guid]::NewGuid().ToString('N')
        Run "$bin/keytool.exe" @('-genkeypair','-storetype','PKCS12','-keystore',$Keystore,'-alias',$Alias,
            '-storepass:env','FIELDNET_EPHEMERAL_PASS','-keyalg','RSA','-keysize','3072','-validity','3650','-dname','CN=Field Network Evaluation')
        $pass = @('--ks-pass','env:FIELDNET_EPHEMERAL_PASS')
        Write-Output 'Evaluation build uses a one-time signing key. Supply -Keystore for upgradable installations.'
    } else { $pass = @() }
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($output)) | Out-Null
    $signed = Join-Path $build 'signed.apk'
    Run "$bt/apksigner.bat" (@('sign','--ks',$Keystore,'--ks-key-alias',$Alias,'--v4-signing-enabled','false','--out',$signed) + $pass + @($aligned))
    Run "$bt/apksigner.bat" @('verify','--verbose','--print-certs',$signed)
    Copy-Item -LiteralPath $signed -Destination $output
    Import-Module (Join-Path $PSScriptRoot '../deploy/NativeRelease.psm1')
    [pscustomobject]@{ Algorithm = 'SHA256'; Hash = (Get-NativeFileHash -Path $output).ToUpperInvariant(); Path = $output }
} finally {
    Remove-Item Env:FIELDNET_EPHEMERAL_PASS -ErrorAction SilentlyContinue
    $resolved = (Resolve-Path -LiteralPath $build).Path
    if ([IO.Path]::GetDirectoryName($resolved).TrimEnd('\') -eq $workRoot.TrimEnd('\') -and
        [IO.Path]::GetFileName($resolved) -match '^fieldnet-[a-f0-9-]{36}$') {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
