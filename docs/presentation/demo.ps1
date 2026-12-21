#requires -Version 7.0
param(
    [ValidateSet('chat','serial','concurrent','single','pair')]
    [string]$Mode='chat',
    [uri]$Url='http://127.0.0.1:8080/'
)
$ErrorActionPreference='Stop'
if ($Mode -in 'serial','concurrent') {
    $old=$env:DIST_INFER_PAIR_URL
    Push-Location "$PSScriptRoot/../.."
    try {
        $env:DIST_INFER_PAIR_URL=$Url.AbsoluteUri.TrimEnd('/')
        $test=if ($Mode -eq 'serial') {'TestLiveManagedPair'} else {'TestLiveManagedPairConcurrent'}
        go test -count=1 -v ./cluster-ctl/scheduler/internal/cluster/transport -run ('^'+$test+'$')
        if ($LASTEXITCODE) {throw '验收未通过'}
    } finally {
        $env:DIST_INFER_PAIR_URL=$old
        Pop-Location
    }
    return
}
$body='{"model":"chat","messages":[{"role":"user","content":"商城测试中，未登录访问购物车返回 HTTP 401。用一句话建议下一步测试。"}],"max_tokens":80}'
$endpoint=[uri]::new($Url,'/v1/chat/completions')
if ($Mode -eq 'chat') {
    $reply=Invoke-RestMethod -Method Post -Uri $endpoint -ContentType 'application/json; charset=utf-8' -Body $body -ResponseHeadersVariable headers
    if (!$headers["X-Request-ID"] -or !($reply.choices[0].message.content).Trim()) {throw "缺少请求 ID 或模型正文"}
    $headers['X-Request-ID']
    $reply.choices[0].message.content
    return
}
$client=[Net.Http.HttpClient]::new()
$client.Timeout=[timespan]::FromSeconds(90)
try {
    $clock=[Diagnostics.Stopwatch]::StartNew()
    $pending=[Collections.Generic.List[object]]::new()
    foreach ($i in 1..60) {
        $content=[Net.Http.StringContent]::new($body,[Text.Encoding]::UTF8,'application/json')
        $pending.Add(@{start=$clock.ElapsedMilliseconds;task=$client.PostAsync($endpoint,$content)})
    }
    $full=0
    $times=[Collections.Generic.List[long]]::new()
    while ($pending.Count) {
        $tasks=[Threading.Tasks.Task[]]$pending.task
        $index=[Threading.Tasks.Task]::WaitAny($tasks)
        $item=$pending[$index]
        $pending.RemoveAt($index)
        $elapsed=$clock.ElapsedMilliseconds-$item.start
        if (!$item.task.IsCompletedSuccessfully) {continue}
        $response=$item.task.Result
        try {
            if ([int]$response.StatusCode -eq 429) {$full++}
            elseif ($response.IsSuccessStatusCode) {
                $result=$response.Content.ReadAsStringAsync().Result | ConvertFrom-Json
                if ($result.choices[0].message.content.Trim()) {$times.Add($elapsed)}
            }
        } catch { Write-Verbose 'Unexpected response body' }
        finally {$response.Dispose()}
    }
    $clock.Stop()
    $times.Sort()
    $report=[ordered]@{
        mode=$Mode.ToLowerInvariant()
        ok=$times.Count
        full=$full
        other=60-$times.Count-$full
        p95=if ($times.Count) {$times[[math]::Ceiling($times.Count*0.95)-1]}
        totalMs=$clock.ElapsedMilliseconds
    }
    $report
    $file='dist-infer-{0}-{1}.json' -f $Mode,(Get-Date -Format yyyyMMdd-HHmmssfff)
    $report | ConvertTo-Json | Set-Content $file -Encoding utf8NoBOM
    Write-Host (Resolve-Path $file)
} finally {$client.Dispose()}
