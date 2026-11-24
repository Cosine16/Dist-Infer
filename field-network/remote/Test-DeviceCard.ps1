#requires -Version 7.2
$ErrorActionPreference = 'Stop'
$blob = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes('test fixture'))
$digest = [Security.Cryptography.SHA256]::HashData([Convert]::FromBase64String($blob))
$pin = 'SHA256:' + [Convert]::ToBase64String($digest).TrimEnd('=')
$fakeDevice = 'RK-000000000123'
function ssh-keygen {
    $global:LASTEXITCODE = 0
    "192.168.137.203 ssh-ed25519 $blob"
}
function ssh {
    if ($args[-1] -eq 'true') {
        $global:LASTEXITCODE = 1
        return
    }
    $global:LASTEXITCODE = 0
    @{
        device=$fakeDevice; credentialVersion='EXAMPLE'; fingerprint=$pin;
        ssid='Test<&>'; password='testing<&>'; fallback='192.168.137.203/24';
        revision=4; tail=@{ip='100.64.0.1'; name='test.example'}
    } | ConvertTo-Json -Compress
}
$script = Join-Path $PSScriptRoot 'New-DeviceCard.ps1'
$path = & $script -IdentityFile $PSCommandPath -KnownHosts $PSCommandPath
$expectedParent = [Environment]::GetFolderPath('LocalApplicationData')
$directory = [IO.Path]::GetDirectoryName($path)
if ([IO.Path]::GetDirectoryName($directory) -ne $expectedParent -or
    [IO.Path]::GetFileName($directory) -notmatch '^FieldCard-[0-9a-f]{32}$' -or
    [IO.Path]::GetFileName($path) -ne "$fakeDevice.html") { throw 'Unexpected output path' }
try {
    $html = Get-Content -LiteralPath $path -Raw
    foreach ($expected in @($fakeDevice, 'Test&lt;&amp;&gt;', 'testing&lt;&amp;&gt;', '待验证', $pin)) {
        if (-not $html.Contains($expected)) { throw 'Unexpected card contents' }
    }
    $acl = Get-Acl -LiteralPath $path
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User
    $rules = @($acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier]))
    if ($rules.Count -ne 1 -or $rules[0].IdentityReference -ne $sid) { throw 'Unexpected card ACL' }
    'Synthetic Windows device card and file ACL passed.'
} finally {
    Remove-Item -LiteralPath $path
    [IO.Directory]::Delete($directory)
}
