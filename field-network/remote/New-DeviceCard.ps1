#requires -Version 7.2
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $IdentityFile,
    [Parameter(Mandatory)][string] $KnownHosts,
    [ipaddress] $BoardAddress = '192.168.137.203',
    [string] $HostKeyAlias
)
$ErrorActionPreference = 'Stop'
$VerbosePreference = 'SilentlyContinue'
$DebugPreference = 'SilentlyContinue'
if (-not $IsWindows) { throw 'Run from the Windows maintenance PC.' }
$wired = $BoardAddress.ToString()
if (!$HostKeyAlias) { $HostKeyAlias = $wired }
$pinFile = (Resolve-Path -LiteralPath $KnownHosts).ProviderPath
$ssh = @('-T', '-oBatchMode=yes', '-oIdentitiesOnly=yes', '-oStrictHostKeyChecking=yes',
    '-oGlobalKnownHostsFile=none', "-oUserKnownHostsFile=`"$pinFile`"",
    '-oUpdateHostKeys=no', '-oHostKeyAlgorithms=ssh-ed25519', "-oHostKeyAlias=$HostKeyAlias",
    '-oConnectTimeout=6', '-i', (Resolve-Path -LiteralPath $IdentityFile).ProviderPath)
$pinLines = @(& ssh-keygen -F $HostKeyAlias -f $pinFile)
if ($LASTEXITCODE) { throw 'The supplied known_hosts has no entry for the wired address.' }
$pins = @(foreach ($line in $pinLines) {
    if ($line -match '^\S+\s+ssh-ed25519\s+(\S+)') {
        $bytes = [Convert]::FromBase64String($Matches[1])
        $hash = [Security.Cryptography.SHA256]::HashData($bytes)
        'SHA256:' + [Convert]::ToBase64String($hash).TrimEnd('=')
    }
})
if ($pins.Count -ne 1) { throw 'Exactly one pinned ED25519 key is required.' }
$reader = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'read-card.py') -Raw
$raw = $reader | & ssh @ssh "root@$wired" 'python3 -'
if ($LASTEXITCODE) { throw 'Board verification or deployed configuration read failed.' }
$card = ($raw -join "`n") | ConvertFrom-Json -AsHashtable
if ($card.fingerprint -cne $pins[0] -or $card.device -cnotmatch '^RK-[A-F0-9]{12}$') {
    throw 'Board identity mismatch.'
}
$tailText = '待验证'
if ($card.tail) {
    $tailAddress = [ipaddress]::Parse($card.tail.ip)
    & ssh @ssh "root@$tailAddress" 'true' 2>$null | Out-Null
    if ($LASTEXITCODE -eq 0) { $tailText = "$($card.tail.name) / $tailAddress" }
}
$card.tail = $tailText
$card.issued = [datetime]::UtcNow.ToString('yyyy-MM-dd HH:mm:ss')
$template = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'card.html') -Raw
$html = [regex]::Replace($template, '\{\{([a-zA-Z]+)\}\}', {
    param($match)
    $field = $match.Groups[1].Value
    if (-not $card.Contains($field)) { throw 'Unexpected template field.' }
    [Net.WebUtility]::HtmlEncode([string]$card[$field])
})
# Fresh personal directory each time. Restrict its ACL before writing any credentials.
$parent = [Environment]::GetFolderPath('LocalApplicationData')
$out = Join-Path $parent ('FieldCard-' + [guid]::NewGuid().ToString('N'))
$directory = New-Item -ItemType Directory -Path $out
$acl = Get-Acl -LiteralPath $out
$acl.SetAccessRuleProtection($true, $false)
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User
$rule = [Security.AccessControl.FileSystemAccessRule]::new($sid, 'FullControl',
    'ContainerInherit,ObjectInherit', 'None', 'Allow')
$acl.SetAccessRule($rule)
Set-Acl -LiteralPath $out -AclObject $acl
$checked = Get-Acl -LiteralPath $out
if (-not $checked.AreAccessRulesProtected -or $checked.Access.Count -ne 1) {
    throw 'Unable to restrict the card directory.'
}
$output = Join-Path $directory.FullName ($card.device + '.html')
[IO.File]::WriteAllText($output, $html, [Text.UTF8Encoding]::new($false))
Write-Output $output
