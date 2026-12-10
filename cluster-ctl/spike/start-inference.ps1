<#
.SYNOPSIS
Starts the fixed local llama.cpp inference experiment.

.DESCRIPTION
Runs the cached Qwen3.5 0.8B Q8_0 model with a 2048-token context, one parallel
slot, and no GPU offload. The model must match the fixed SHA-256 before startup.
The listen address and port are required so no occupied example endpoint becomes
an implicit choice. The HTTP listener has no authentication or TLS and is only
for an isolated trusted network. This experiment does not register nodes or start
scheduler monitoring.

.PARAMETER ListenAddress
Required host or IP address to bind. Use the same origin in the scheduler backend URL.

.PARAMETER Port
Required HTTP port from 1 through 65535. Choose a free port and configure the same
origin in the scheduler backend URL; no default port is selected.

.PARAMETER Server
llama-server executable. Defaults to the cached b12758 Windows binary.

.PARAMETER Model
Qwen3.5 0.8B Q8_0 GGUF file. Defaults to the cached experiment model.

.EXAMPLE
./cluster-ctl/spike/start-inference.ps1 -ListenAddress 127.0.0.1 -Port 18081

.NOTES
Stop llama-server with Ctrl+C. Model and tool caches remain outside Git. A local
health check does not prove board-to-host HTTP access; firewall and routing need separate validation.
#>
param(
  [Parameter(Mandatory = $true)]
  [ValidateNotNullOrEmpty()]
  [string]$ListenAddress,
  [Parameter(Mandatory = $true)]
  [ValidateRange(1, 65535)]
  [int]$Port,
  [string]$Server = "$PSScriptRoot/../../.cache/llama-b12758/llama-server.exe",
  [string]$Model = "$PSScriptRoot/../../.cache/Qwen3.5-0.8B-Q8_0.gguf"
)
$ErrorActionPreference = 'Stop'
if (!(Test-Path -LiteralPath $Server -PathType Leaf)) { throw "llama-server not found: $Server" }
if (!(Test-Path -LiteralPath $Model -PathType Leaf)) { throw "Model not found: $Model" }
$expected = '49738991D8D1441056F9048043A518BF61FF8C83BB51EED9B621358F7797DA30'
if ((Get-FileHash -Algorithm SHA256 -LiteralPath $Model).Hash -ne $expected) { throw 'Model checksum mismatch or incomplete download' }
& $Server --model $Model --host $ListenAddress --port $Port --ctx-size 2048 --parallel 1 --n-gpu-layers 0
if ($LASTEXITCODE -ne 0) { throw "llama-server exited with code $LASTEXITCODE" }
