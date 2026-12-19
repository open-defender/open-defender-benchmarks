<#
.SYNOPSIS
Runs Open Defender benchmark suites on Windows.
.EXAMPLE
.\scripts\run-benchmarks.ps1 -AgentPath 'C:\Downloads\open-defender_amd64' -Suites smoke
#>
[CmdletBinding()]
param(
    [string]$AgentPath,
    [string[]]$Suites = @('smoke', 'ip-1000', 'quick'),
    [string]$Box = 'bento/ubuntu-24.04',
    [string]$BoxVersion = '202510.26.0',
    [ValidateSet(1, 2)]
    [int]$VmCpus = 1,
    [ValidatePattern('^(auto|[1-9][0-9]*)$')]
    [string]$Workers = '1'
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# The batch launcher can pass multiple suites as a single comma-separated argument.
$selectedSuites = @($Suites | ForEach-Object { $_ -split ',' } |
    ForEach-Object { $_.Trim() })
if ($selectedSuites.Count -eq 0) {
    throw 'Select at least one benchmark suite.'
}
foreach ($suite in $selectedSuites) {
    if ($suite -cnotin @('smoke', 'ip-1000', 'quick', 'monitors', 'firewall', 'reference')) {
        throw "Unknown suite: $suite"
    }
}

$repoRoot = Split-Path -Parent $PSScriptRoot
$previousPath = $env:Path
$previousVmCpus = [Environment]::GetEnvironmentVariable('BENCH_VM_CPUS', 'Process')
$previousGoToolchain = [Environment]::GetEnvironmentVariable('GOTOOLCHAIN', 'Process')
$previousGoProxy = [Environment]::GetEnvironmentVariable('GOPROXY', 'Process')
try {
    foreach ($directory in @(
        (Join-Path $env:ProgramFiles 'Oracle\VirtualBox'),
        (Join-Path $env:ProgramFiles 'Vagrant\bin')
    )) {
        if (Test-Path -LiteralPath $directory -PathType Container) {
            $env:Path = "$directory;$env:Path"
        }
    }

    foreach ($command in @('go.exe', 'vagrant.exe', 'VBoxManage.exe')) {
        if (-not (Get-Command $command -CommandType Application -ErrorAction SilentlyContinue)) {
            throw "Command not found on PATH: $command"
        }
    }

    if ([string]::IsNullOrWhiteSpace($AgentPath)) {
        $AgentPath = (Read-Host 'Path to the Linux amd64 Open Defender binary').Trim().Trim('"')
    }
    if ([string]::IsNullOrWhiteSpace($AgentPath) -or
        -not (Test-Path -LiteralPath $AgentPath -PathType Leaf)) {
        throw "Open Defender binary not found: $AgentPath"
    }
    $agent = (Get-Item -LiteralPath $AgentPath).FullName
    $sha256 = (Get-FileHash -LiteralPath $agent -Algorithm SHA256).Hash
    $env:BENCH_VM_CPUS = [string]$VmCpus
    $env:GOTOOLCHAIN = 'local'
    $env:GOPROXY = 'off'
    Write-Host "vCPUs per VM: $VmCpus"
    Write-Host "Parallel workers: $Workers"

    Push-Location -LiteralPath $repoRoot
    try {
        & go.exe run ./cmd/bench doctor
        if ($LASTEXITCODE -ne 0) {
            throw "Benchmark preflight failed with exit code $LASTEXITCODE."
        }

        foreach ($suite in $selectedSuites) {
            Write-Host ''
            Write-Host "Running $suite"
            $benchArguments = @(
                'run', './cmd/bench', 'run',
                '--suite', $suite,
                '--agent', $agent,
                '--agent-sha256', $sha256,
                '--box', $Box,
                '--box-version', $BoxVersion,
                '--workers', [string]$Workers
            )
            & go.exe @benchArguments
            if ($LASTEXITCODE -ne 0) {
                throw "Suite $suite failed with exit code $LASTEXITCODE. Check results for diagnostics."
            }
        }
        Write-Host "Reports are in $(Join-Path $repoRoot 'results')."
    }
    finally {
        Pop-Location
    }
}
finally {
    $env:Path = $previousPath
    [Environment]::SetEnvironmentVariable('BENCH_VM_CPUS', $previousVmCpus, 'Process')
    [Environment]::SetEnvironmentVariable('GOTOOLCHAIN', $previousGoToolchain, 'Process')
    [Environment]::SetEnvironmentVariable('GOPROXY', $previousGoProxy, 'Process')
}
