param(
    [Parameter(Mandatory)][string]$Sdk,
    [Parameter(Mandatory)][string]$Jdk,
    [Parameter(Mandatory)][string]$OutputApk,
    [string]$Keystore,
    [string]$Alias = 'fieldnet',
    [string]$WorkDirectory = [IO.Path]::GetTempPath()
)
$ErrorActionPreference = 'Stop'
$env:JAVA_HOME = $Jdk
$workRoot = (Resolve-Path -LiteralPath $WorkDirectory).Path
$build = Join-Path $workRoot ("fieldnet-" + [guid]::NewGuid())
$bt = Join-Path $Sdk 'build-tools/36.0.0'
$api = Join-Path $Sdk 'platforms/android-33/android.jar'
$classes = Join-Path $build 'classes'
$dex = Join-Path $build 'dex'
$bin = Join-Path $Jdk 'bin'
$output = [IO.Path]::GetFullPath($OutputApk)
function Run([string]$exe, [string[]]$a) {
    & $exe @a
    if ($LASTEXITCODE -ne 0) { throw "$exe returned $LASTEXITCODE" }
}
New-Item -ItemType Directory -Path $classes,$dex | Out-Null
try {
    $source = @(Get-ChildItem "$PSScriptRoot/src","$PSScriptRoot/../config/src" -Recurse -Filter '*.java' | ForEach-Object FullName)
    Run "$bin/javac.exe" (@('-encoding','UTF-8','--release','8','-classpath',$api,'-d',$classes) + $source)
    $jar = Join-Path $build 'classes.jar'
    $jarTemp = "-J-Djava.io.tmpdir=$build"
    Run "$bin/jar.exe" @($jarTemp,'cf',$jar,'-C',$classes,'.')
    Run "$bt/d8.bat" @('--min-api','30','--lib',$api,'--output',$dex,$jar)
    $unsigned = Join-Path $build 'unsigned.apk'
    Run "$bt/aapt2.exe" @('link','-I',$api,'--manifest',"$PSScriptRoot/AndroidManifest.xml",'-o',$unsigned)
    Run "$bin/jar.exe" @($jarTemp,'uf',$unsigned,'-C',$dex,'classes.dex')
    $aligned = Join-Path $build 'aligned.apk'
    Run "$bt/zipalign.exe" @('-f','4',$unsigned,$aligned)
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
    Get-FileHash -LiteralPath $output -Algorithm SHA256
} finally {
    Remove-Item Env:FIELDNET_EPHEMERAL_PASS -ErrorAction SilentlyContinue
    $resolved = (Resolve-Path -LiteralPath $build).Path
    if ([IO.Path]::GetDirectoryName($resolved).TrimEnd('\') -eq $workRoot.TrimEnd('\') -and
        [IO.Path]::GetFileName($resolved) -match '^fieldnet-[a-f0-9-]{36}$') {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
