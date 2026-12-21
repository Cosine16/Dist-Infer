#requires -Version 7
param([string]$Scheduler="../../.cache/class-scheduler.exe",
      [string]$Server="../../.cache/dual-machine/node-local/bin/llama-server/llama-server.exe",
      [string]$Model="../../.cache/dual-machine/node-local/models/ms.gguf",
      [switch]$ExternalBackend,[string]$Alias="chat",[switch]$Verify)
$ErrorActionPreference="Stop"
$llm=$sched=$ready=$null
Push-Location $PSScriptRoot
$dir=New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid()))
$old=$env:CLUSTER_ADMIN_TOKEN
if($Verify -and !$env:NODE_PATH){
    $env:NODE_PATH="$env:USERPROFILE/.cache/codex-runtimes/codex-primary-runtime/dependencies/node/node_modules"
}
try {
    $port=if ($ExternalBackend) {8081} else {19281}
    foreach($p in $(if($ExternalBackend){19280}else{19280,19281})){
        $probe=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,$p)
        try {$probe.Start()} finally {$probe.Stop()}
    }
    if (!$ExternalBackend){
        $llm=Start-Process (Resolve-Path $Server).Path -WindowStyle Hidden -PassThru -ArgumentList @('-m',('"' + (Resolve-Path $Model).Path + '"'),'--alias',$Alias,'--host','127.0.0.1','--port',"$port",'-np','1','-c','2048','-t','4','-ngl','0','--no-webui') -RedirectStandardError "$dir/llm.log"
    }
    $cfg=@{
        listen_address='127.0.0.1:19280'; max_request_body_bytes=1048576
        execution_timeout='90s';health_check_interval='1s';health_check_timeout='1s';shutdown_timeout='5s'
        debug=@{enabled=$true;capacity=2;timeout='60s'}
        monitor=@{instance_id='class-demo';refresh_interval='1s'}
        backends=@(@{id='local-model';url="http://127.0.0.1:$port/v1/chat/completions";health_path='/health';max_concurrency=1})
        models=@(@{id='chat';queue_capacity=4;queue_timeout='15s';backends=@(@{instance_id='local-model';backend_model=$Alias})})
    }
    $cfg|ConvertTo-Json -Depth 8|Set-Content "$dir/demo.json"
    $env:CLUSTER_ADMIN_TOKEN=[Convert]::ToHexString([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
    $sched=Start-Process (Resolve-Path $Scheduler).Path -WindowStyle Hidden -PassThru -ArgumentList @('-config',('"' + "$dir/demo.json" + '"')) -RedirectStandardError "$dir/scheduler.log"
    foreach($i in 1..60){
        Start-Sleep -Seconds 1
        if($sched.HasExited -or ($llm -and $llm.HasExited)){Get-Content "$dir/*.log" -Tail 4;throw "启动失败，请在非投屏窗口检查 $dir"}
        try { $ready=Invoke-RestMethod "http://127.0.0.1:$port/health" -TimeoutSec 2; break } catch {}
    }
    if(!$ready){throw '模型未就绪'}
    Start-Sleep 2
    if($Verify){node verify.cjs; if($LASTEXITCODE){throw '浏览器检查失败'}}
    else{
        Write-Host '仅在投屏前复制临时口令，连接后清屏。不要分享此窗口。'
        Write-Host $env:CLUSTER_ADMIN_TOKEN
        Read-Host '连接调度调试后回车清屏' | Out-Null
        Clear-Host
        Read-Host 'http://127.0.0.1:19280/ 演示结束按回车关闭' | Out-Null
    }
} finally {
    $env:CLUSTER_ADMIN_TOKEN=$old
    foreach($proc in @($sched,$llm)){if($proc -and !$proc.HasExited){$proc.Kill();$proc.WaitForExit()}}
    Pop-Location
}
