<#
.SYNOPSIS
Starts the fixed local llama.cpp inference experiment.

.DESCRIPTION
Runs the cached Qwen3.5 0.8B Q8_0 model with a 2048-token context, one parallel
slot, and no GPU offload. The model must match the fixed SHA-256 before startup.
The HTTP listener has no authentication or TLS and is only for an isolated trusted
network. This experiment does not register nodes or start scheduler monitoring.

.PARAMETER ListenAddress
Host address to bind. Defaults to 192.168.137.1, the original wired experiment host.

.PARAMETER Port
HTTP port. Defaults to 8080.

.PARAMETER Server
llama-server executable. Defaults to the cached b12758 Windows binary.

.PARAMETER Model
Qwen3.5 0.8B Q8_0 GGUF file. Defaults to the cached experiment model.

.EXAMPLE
./cluster/spike/start-inference.ps1 -ListenAddress 192.168.137.1 -Port 8080

.NOTES
Stop llama-server with Ctrl+C. Model and tool caches remain outside Git. A local
health check does not prove board-to-host HTTP access; firewall and routing need separate validation.
#>
param(
  [string]$ListenAddress = '192.168.137.1',
  [int]$Port = 8080,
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
