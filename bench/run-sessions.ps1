# Runs benchmark sessions until sessions.csv holds $Target paired sessions.
#
# Why this exists: bench.ps1 runs exactly one session, and a bare `for (1..6)`
# loop dies with its parent process (an editor/harness restart, a closed
# terminal, a dropped SSH session) and loses track of how far it got.
#
# This wrapper is:
#   * resumable  - it counts sessions.csv and only runs what is missing,
#   * detached   - -Detach spawns the run via the WMI provider host, so it is not
#                  a child of the calling process/shell and survives that process
#                  (terminal, editor, agent harness) dying or being killed,
#   * guarded    - battery floor, one retry per session, always thaws at the end.
#
# Usage:
#   powershell -ExecutionPolicy Bypass -File bench\run-sessions.ps1 -PlanOnly
#   powershell -ExecutionPolicy Bypass -File bench\run-sessions.ps1
#   powershell -ExecutionPolicy Bypass -File bench\run-sessions.ps1 -Detach
#   powershell -ExecutionPolicy Bypass -File bench\run-sessions.ps1 -Target 3
#
# Log: bench\results\run-all.log

param(
    [int]$Target = 6,
    [double]$MinutesPerArm = 5,
    [int]$SampleSec = 5,
    [int]$WarmupSec = 45,
    [int]$MinBatteryPct = 20,
    [int]$MaxAttemptsPerSession = 2,
    [int]$RetryDelaySec = 30,
    [bool]$Offline = $true,
    [bool]$NoPowerTweaks = $false,
    [switch]$Detach,
    [switch]$PlanOnly
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$bench = Join-Path $root 'bench\bench.ps1'
$coma = Join-Path $root 'coma.exe'
$resultsDir = Join-Path $root 'bench\results'
$sessionsCsv = Join-Path $resultsDir 'sessions.csv'
$logPath = Join-Path $resultsDir 'run-all.log'
$detachPidPath = Join-Path $resultsDir 'run-all.pid'

New-Item -ItemType Directory -Force -Path $resultsDir | Out-Null

function Log {
    param([string]$Message)
    $line = "{0} {1}" -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $Message
    Add-Content -Path $logPath -Value $line
    Write-Host $line
}

function Get-DoneCount {
    if (-not (Test-Path $sessionsCsv)) { return 0 }
    return @(Import-Csv $sessionsCsv).Count
}

function Get-BatteryPct {
    try {
        $vals = @(Get-CimInstance -ClassName Win32_Battery -ErrorAction SilentlyContinue |
            Where-Object { $null -ne $_.EstimatedChargeRemaining } |
            ForEach-Object { [double]$_.EstimatedChargeRemaining })
        if ($vals.Count -gt 0) { return [math]::Round(($vals | Measure-Object -Average).Average, 0) }
    } catch { }
    return $null
}

function Get-PowerOnline {
    try {
        $b = Get-CimInstance -Namespace root\wmi -ClassName BatteryStatus -ErrorAction SilentlyContinue |
            Select-Object -First 1
        if ($null -ne $b) { return [bool]$b.PowerOnline }
    } catch { }
    return $null
}

function Start-Detached {
    # Create the run through the WMI provider host: the new powershell.exe is a
    # child of WmiPrvSE.exe, not of us, so killing our process tree (harness
    # restart, closed terminal, Ctrl+C) cannot take it down.
    $argLine = "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`" -Target $Target -MinutesPerArm $MinutesPerArm -SampleSec $SampleSec -WarmupSec $WarmupSec -MinBatteryPct $MinBatteryPct"
    if (-not $Offline) { $argLine += ' -Offline:$false' }
    if ($NoPowerTweaks) { $argLine += ' -NoPowerTweaks:$true' }

    $res = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{
        CommandLine          = "powershell.exe $argLine"
        CurrentDirectory     = $root
        ProcessStartupInformation = (New-CimInstance -ClassName Win32_ProcessStartup -ClientOnly -Property @{ ShowWindow = [uint16]0 })
    }
    if ($res.ReturnValue -ne 0) { throw "Win32_Process.Create failed (ReturnValue=$($res.ReturnValue))" }
    Set-Content -Path $detachPidPath -Value $res.ProcessId
    return [int]$res.ProcessId
}

function Stop-Detached {
    if (-not (Test-Path $detachPidPath)) { return }
    Remove-Item -Path $detachPidPath -Force -ErrorAction SilentlyContinue
}

# Runs a program and logs its output. PowerShell 5.1 turns redirected stderr output into errors,
# which 'Stop' would throw. Check $LASTEXITCODE afterwards.
function Invoke-Logged {
    param([string]$Exe, [object[]]$Arguments, [switch]$Show)
    $ErrorActionPreference = 'Continue'
    & $Exe @Arguments 2>&1 | ForEach-Object {
        Add-Content -Path $logPath -Value "$_"
        if ($Show) { Write-Host "$_" }
    }
}

function Invoke-Thaw {
    Invoke-Logged $coma @('thaw')
    if ($LASTEXITCODE -ne 0) { Log "WARNING: coma thaw failed (exit $LASTEXITCODE) - run it again by hand" }
}

function Get-ComaMode {
    $ErrorActionPreference = 'Continue'
    $raw = & $coma status --json 2>$null | Out-String
    if ($LASTEXITCODE -ne 0) { return $null }
    try { return ($raw | ConvertFrom-Json).mode } catch { return $null }
}

# --- detach: hand the whole run to the WMI provider host and return ---------
if ($Detach) {
    $done = Get-DoneCount
    if ($done -ge $Target) {
        Write-Host "Already have $done/$Target sessions - nothing to do."
        exit 0
    }
    $pid2 = Start-Detached
    Write-Host "Detached as PID $pid2 - running $($Target - $done) more session(s)."
    Write-Host "Progress: bench\results\run-all.log   Results: bench\results\report.md"
    Write-Host "Stop early with: Stop-Process -Id $pid2"
    exit 0
}

# --- one-off safety: never start while frozen -------------------------------
$mode = Get-ComaMode
if ($mode -and $mode -ne 'normal') {
    Log "mode was '$mode' on startup - thawing first"
    Invoke-Thaw
}

$done = Get-DoneCount
$todo = $Target - $done

Log "=== run-sessions start: $done/$Target done, $todo to run ==="

if ($todo -le 0) {
    Log "nothing to do (already at $done/$Target)"
    Stop-Detached
    exit 0
}

if ($PlanOnly) {
    $pct = Get-BatteryPct
    Log "plan: would run $todo session(s) at $MinutesPerArm min/arm, battery ${pct}%, offline=$Offline"
    exit 0
}

$benchArgs = @('-ExecutionPolicy', 'Bypass', '-File', $bench,
    '-MinutesPerArm', $MinutesPerArm, '-SampleSec', $SampleSec, '-WarmupSec', $WarmupSec)
if ($Offline) { $benchArgs += '-Offline' }
if ($NoPowerTweaks) { $benchArgs += '-NoPowerTweaks' }

$failed = $false
try {
    for ($i = 1; $i -le $todo; $i++) {
        $pct = Get-BatteryPct
        $online = Get-PowerOnline
        Log "--- session $i/$todo (overall $($done + $i)/$Target) - battery ${pct}%, charging=$online ---"

        if ($online -eq $true) { Log 'ABORT: laptop is plugged in'; $failed = $true; break }
        if ($null -ne $pct -and $pct -lt $MinBatteryPct) {
            Log "ABORT: battery ${pct}% below ${MinBatteryPct}% floor"
            $failed = $true
            break
        }

        $ok = $false
        for ($attempt = 1; $attempt -le $MaxAttemptsPerSession -and -not $ok; $attempt++) {
            Log "attempt $attempt of $MaxAttemptsPerSession"
            Invoke-Logged 'powershell' $benchArgs -Show
            $code = $LASTEXITCODE
            if ($code -eq 0) {
                $ok = $true
                Log "session $i ok"
            } else {
                Log "session $i failed (exit $code) - thawing and retrying in ${RetryDelaySec}s"
                Invoke-Thaw
                Start-Sleep -Seconds $RetryDelaySec
            }
        }
        if (-not $ok) { Log "STOP: session $i failed $MaxAttemptsPerSession time(s)"; $failed = $true; break }
    }
}
finally {
    # Never leave the machine frozen, and never leave a stale scheduled task.
    Invoke-Thaw
    Stop-Detached
    $final = Get-DoneCount
    Log "=== run-sessions end: $final/$Target sessions collected$(if ($failed) { ' (stopped early)' }) ==="
    Log "report: bench\results\report.md"
}

