# Clamshell power benchmark: baseline (no Clamshell) vs Coma Mode.
# Each session runs both arms back to back and alternates which comes first
# (AB, BA, AB, ...) so battery level / order effects cancel out. Rich per-sample
# telemetry goes to CSV, per-session comparisons append to sessions.csv, and a
# README-ready report.md is regenerated after every session.
#
# Usage:
#   powershell -ExecutionPolicy Bypass -File bench\bench.ps1 -MinutesPerArm 5 -Offline
#   powershell -ExecutionPolicy Bypass -File bench\bench.ps1 -MinutesPerArm 5 -Offline -Order ba
#   powershell -ExecutionPolicy Bypass -File bench\bench.ps1 -Arm baseline
#   powershell -ExecutionPolicy Bypass -File bench\bench.ps1 -Arm coma

param(
    [ValidateSet('baseline', 'coma', 'both')]
    [string]$Arm = 'both',
    [ValidateSet('auto', 'ab', 'ba')]
    [string]$Order = 'auto',
    [double]$MinutesPerArm = 5,
    [int]$SampleSec = 5,
    [int]$WarmupSec = 45,
    [switch]$Offline,
    [switch]$NoPowerTweaks
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$coma = Join-Path $root 'coma.exe'
if (-not (Test-Path $coma)) { throw "coma.exe not found at $coma (run 'go build -o coma.exe .' first)" }
$resultsDir = Join-Path $PSScriptRoot 'results'
New-Item -ItemType Directory -Force -Path $resultsDir | Out-Null
$script:ThermalAvailable = $false
try {
    $null = Get-CimInstance -Namespace root\wmi -ClassName MSAcpi_ThermalZoneTemperature -ErrorAction Stop | Select-Object -First 1
    $script:ThermalAvailable = $true
} catch { $script:ThermalAvailable = $false }

# --- WMI / power helpers ---------------------------------------------------
function Get-PowerSettingMinutes {
    param([string]$Sub, [string]$Setting)
    $out = & powercfg /query SCHEME_CURRENT $Sub $Setting 2>$null
    $line = $out | Select-String -Pattern 'Current DC Power Setting Index:\s*0x([0-9a-fA-F]+)'
    if (-not $line) { return $null }
    $hex = $line.Matches[0].Groups[1].Value
    return [math]::Round([Convert]::ToInt32($hex, 16) / 60.0, 2)
}

function Get-CpuCapPct {
    try {
        $out = & powercfg /query SCHEME_CURRENT SUB_PROCESSOR PROCTHROTTLEMAX 2>$null
        $line = $out | Select-String -Pattern 'Current DC Power Setting Index:\s*0x([0-9a-fA-F]+)'
        if ($line) { return [Convert]::ToInt32($line.Matches[0].Groups[1].Value, 16) }
    } catch { }
    return $null
}

function Get-BatterySample {
    $b = Get-CimInstance -Namespace root\wmi -ClassName BatteryStatus -ErrorAction Stop | Select-Object -First 1
    if ($null -eq $b) { throw 'No BatteryStatus WMI data (is this a laptop on battery?)' }
    return $b
}

function Get-BatteryPct {
    try {
        $vals = @(Get-CimInstance -ClassName Win32_Battery -ErrorAction SilentlyContinue |
            Where-Object { $null -ne $_.EstimatedChargeRemaining } |
            ForEach-Object { [double]$_.EstimatedChargeRemaining })
        if ($vals.Count -gt 0) { return [math]::Round(($vals | Measure-Object -Average).Average, 1) }
    } catch { }
    return $null
}

# PowerShell 5.1 turns redirected stderr output into errors, which 'Stop' would throw.
function Get-ComaStatus {
    $ErrorActionPreference = 'Continue'
    $raw = & $coma status --json 2>$null | Out-String
    if ($LASTEXITCODE -ne 0) { return $null }
    try { return $raw | ConvertFrom-Json } catch { return $null }
}

function Invoke-Thaw {
    $ErrorActionPreference = 'Continue'
    $out = & $coma thaw 2>&1 | ForEach-Object { "$_" }
    if ($LASTEXITCODE -eq 0) { return $true }
    Write-Warning "coma thaw failed (exit $LASTEXITCODE): $($out -join ' ')"
    return $false
}

function Get-PerfCounters {
    $result = @{ cpu = $null; perf = $null; mem = $null; disk = $null; net = $null }
    $names = @(
        '\Processor(_Total)\% Processor Time',
        '\Processor Information(_Total)\% Processor Performance',
        '\Memory\Available MBytes',
        '\PhysicalDisk(_Total)\Disk Bytes/sec',
        '\Network Interface(*)\Bytes Total/sec'
    )
    try {
        $samples = (Get-Counter -Counter $names -MaxSamples 1 -ErrorAction Stop).CounterSamples
        foreach ($s in $samples) {
            $p = $s.Path.ToLowerInvariant()
            if ($p -like '*processor information(_total)\% processor performance') { $result.perf = [double]$s.CookedValue }
            elseif ($p -like '*processor(_total)\% processor time') { $result.cpu = [double]$s.CookedValue }
            elseif ($p -like '*memory\available mbytes') { $result.mem = [double]$s.CookedValue }
            elseif ($p -like '*physicaldisk(_total)\disk bytes/sec') { $result.disk = [double]$s.CookedValue }
            elseif ($p -like '*network interface(*)\bytes total/sec') {
                if ($null -eq $result.net) { $result.net = 0.0 }
                $result.net += [double]$s.CookedValue
            }
        }
        if ($null -eq $result.cpu) {
            $result.cpu = (Get-CimInstance -ClassName Win32_Processor -ErrorAction SilentlyContinue |
                Measure-Object -Property LoadPercentage -Average).Average
        }
    } catch {
        try {
            $result.cpu = (Get-CimInstance -ClassName Win32_Processor -ErrorAction SilentlyContinue |
                Measure-Object -Property LoadPercentage -Average).Average
        } catch { }
    }
    return $result
}

function Get-TempC {
    if (-not $script:ThermalAvailable) { return $null }
    try {
        $zones = @(Get-CimInstance -Namespace root\wmi -ClassName MSAcpi_ThermalZoneTemperature -ErrorAction Stop)
        $temps = @($zones | Where-Object { $null -ne $_.CurrentTemperature } | ForEach-Object { $_.CurrentTemperature / 10.0 - 273.15 })
        if ($temps.Count -gt 0) { return [math]::Round(($temps | Measure-Object -Average).Average, 1) }
    } catch { }
    return $null
}

# --- Stats helpers ---------------------------------------------------------
function Get-TCrit {
    param([int]$Df)
    $t = @{ 1 = 12.706; 2 = 4.303; 3 = 3.182; 4 = 2.776; 5 = 2.571; 6 = 2.447; 7 = 2.365; 8 = 2.306;
            9 = 2.262; 10 = 2.228; 11 = 2.201; 12 = 2.179; 13 = 2.160; 14 = 2.145; 15 = 2.131;
            16 = 2.120; 17 = 2.110; 18 = 2.101; 19 = 2.093; 20 = 2.086; 21 = 2.080; 22 = 2.074;
            23 = 2.069; 24 = 2.064; 25 = 2.060; 26 = 2.056; 27 = 2.052; 28 = 2.048; 29 = 2.045; 30 = 2.042 }
    if ($Df -le 0) { return 0 }
    if ($t.ContainsKey($Df)) { return $t[$Df] }
    return 1.96
}

function Get-Stats {
    param([double[]]$Values)
    $vals = @($Values | Where-Object { $null -ne $_ -and -not [double]::IsNaN($_) })
    if ($vals.Count -eq 0) { return $null }
    $n = $vals.Count
    $sorted = @($vals | Sort-Object)
    $mean = ($vals | Measure-Object -Average).Average
    $median = if ($n % 2 -eq 1) { $sorted[[int][math]::Floor($n / 2)] } else { ($sorted[$n / 2 - 1] + $sorted[$n / 2]) / 2 }
    $sd = 0.0
    if ($n -gt 1) {
        $sumSq = 0.0
        foreach ($v in $vals) { $sumSq += [math]::Pow($v - $mean, 2) }
        $sd = [math]::Sqrt($sumSq / ($n - 1))
    }
    $ci = if ($n -gt 1) { (Get-TCrit ($n - 1)) * $sd / [math]::Sqrt($n) } else { 0.0 }
    $p = {
        param($q)
        if ($n -eq 1) { return $sorted[0] }
        $idx = $q * ($n - 1)
        $lo = [math]::Floor($idx); $hi = [math]::Ceiling($idx)
        if ($lo -eq $hi) { return $sorted[$lo] }
        return $sorted[$lo] + ($sorted[$hi] - $sorted[$lo]) * ($idx - $lo)
    }
    return [pscustomobject]@{
        n      = $n
        mean   = [math]::Round($mean, 3)
        median = [math]::Round($median, 3)
        sd     = [math]::Round($sd, 3)
        ci95   = [math]::Round($ci, 3)
        min    = [math]::Round($sorted[0], 3)
        max    = [math]::Round($sorted[-1], 3)
        p10    = [math]::Round((& $p 0.10), 3)
        p90    = [math]::Round((& $p 0.90), 3)
    }
}

function Get-Slope {
    # Least-squares slope of y over x (units of y per unit x).
    param([double[]]$X, [double[]]$Y)
    $n = $X.Count
    if ($n -lt 2) { return $null }
    $mx = ($X | Measure-Object -Average).Average
    $my = ($Y | Measure-Object -Average).Average
    $num = 0.0; $den = 0.0
    for ($i = 0; $i -lt $n; $i++) {
        $num += ($X[$i] - $mx) * ($Y[$i] - $my)
        $den += [math]::Pow($X[$i] - $mx, 2)
    }
    if ($den -eq 0) { return $null }
    return $num / $den
}

function Get-Pearson {
    param([double[]]$X, [double[]]$Y)
    $n = $X.Count
    if ($n -lt 3) { return $null }
    $mx = ($X | Measure-Object -Average).Average
    $my = ($Y | Measure-Object -Average).Average
    $num = 0.0; $dx = 0.0; $dy = 0.0
    for ($i = 0; $i -lt $n; $i++) {
        $num += ($X[$i] - $mx) * ($Y[$i] - $my)
        $dx += [math]::Pow($X[$i] - $mx, 2)
        $dy += [math]::Pow($Y[$i] - $my, 2)
    }
    if ($dx -eq 0 -or $dy -eq 0) { return $null }
    return $num / [math]::Sqrt($dx * $dy)
}

function Get-Fmt {
    param($Value, [string]$Format = '0.00')
    if ($null -eq $Value) { return 'n/a' }
    return ([double]$Value).ToString($Format)
}

# --- One arm ---------------------------------------------------------------
function Invoke-Arm {
    param([string]$Name, [double]$Minutes, [int]$SessionNumber)

    $totalSec = [int]($Minutes * 60)
    $sampleCount = [math]::Ceiling($totalSec / $SampleSec)
    $rows = New-Object System.Collections.Generic.List[object]
    $comaProc = $null

    try {
        if ($Name -eq 'coma') {
            $st = Get-ComaStatus
            if ($st -and $st.mode -ne 'normal') { throw 'Already in coma mode - run coma thaw first.' }
            $enterArgs = @('enter', '--live')
            if ($Offline) { $enterArgs += '--offline' }
            $outLog = Join-Path $resultsDir 'coma-enter.out.log'
            $errLog = Join-Path $resultsDir 'coma-enter.err.log'
            $comaProc = Start-Process -FilePath $coma -ArgumentList $enterArgs -WorkingDirectory $root `
                -PassThru -WindowStyle Hidden -RedirectStandardOutput $outLog -RedirectStandardError $errLog
            $ok = $false
            for ($i = 0; $i -lt 20; $i++) {
                Start-Sleep -Seconds 1
                $st = Get-ComaStatus
                if ($st -and $st.mode -eq 'coma') { $ok = $true; break }
            }
            if (-not $ok) { throw "coma did not enter Coma Mode (see $errLog)" }
            Write-Host "  Coma Mode active: frozen=$($st.frozen) battery=$($st.battery)%"
            Start-Sleep -Seconds 3
        }
        else {
            $st = Get-ComaStatus
            if ($st -and $st.mode -ne 'normal') { throw 'Coma Mode is active - run coma thaw before the baseline arm.' }
        }

        Write-Host "Arm '$Name': sampling $Minutes min (warmup ${WarmupSec}s excluded)..."
        # Static / slow values: read once per arm (cap and mode are constant during an arm).
        $cap = Get-CpuCapPct
        $armStatus = Get-ComaStatus
        $armMode = if ($armStatus) { $armStatus.mode } else { '' }
        $armFrozen = if ($armStatus) { $armStatus.frozen } else { 0 }

        # Warm up WMI / perf-counter providers so the first sample is not delayed.
        try { $null = Get-BatterySample } catch { }
        try { $null = Get-PerfCounters } catch { }
        try { $null = Get-BatteryPct } catch { }
        try { $null = Get-TempC } catch { }

        $start = Get-Date
        for ($i = 0; $i -lt $sampleCount; $i++) {
            $tick = $start.AddSeconds($i * $SampleSec)
            $waitMs = ($tick - (Get-Date)).TotalMilliseconds
            if ($waitMs -gt 0) { Start-Sleep -Milliseconds ([int]$waitMs) }
            $now = Get-Date
            $elapsed = ($now - $start).TotalSeconds
            try {
                $batt = Get-BatterySample
                $pf = Get-PerfCounters
                $pct = Get-BatteryPct
                $temp = Get-TempC
                $rows.Add([pscustomobject]@{
                    session      = $SessionNumber
                    arm          = $Name
                    elapsed_s    = [math]::Round($elapsed, 1)
                    timestamp    = $now.ToString('o')
                    discharge_mw = [double]$batt.DischargeRate
                    charge_mw    = [double]$batt.ChargeRate
                    capacity_mwh = [double]$batt.RemainingCapacity
                    voltage_mv   = [double]$batt.Voltage
                    battery_pct  = $pct
                    online       = [bool]$batt.PowerOnline
                    cpu_pct      = if ($null -ne $pf.cpu) { [math]::Round([double]$pf.cpu, 1) } else { $null }
                    perf_pct     = if ($null -ne $pf.perf) { [math]::Round([double]$pf.perf, 1) } else { $null }
                    cpu_cap_pct  = $cap
                    mem_free_mb  = if ($null -ne $pf.mem) { [math]::Round([double]$pf.mem, 1) } else { $null }
                    disk_mbs     = if ($null -ne $pf.disk) { [math]::Round([double]$pf.disk / 1MB, 2) } else { $null }
                    net_mbps     = if ($null -ne $pf.net) { [math]::Round([double]$pf.net * 8 / 1MB, 3) } else { $null }
                    temp_c       = $temp
                    mode         = $armMode
                    frozen       = $armFrozen
                })
            } catch {
                Write-Warning "sample failed: $_"
            }
        }
    }
    finally {
        if ($Name -eq 'coma') {
            Write-Host '  Thawing...'
            $thawed = Invoke-Thaw
            if ($comaProc -and -not $comaProc.HasExited) {
                try { $comaProc.WaitForExit(3000) | Out-Null } catch { }
                if (-not $comaProc.HasExited) { try { $comaProc.Kill() } catch { } }
            }
            if (-not $thawed) { throw 'Coma did not thaw, so the next arm would measure the wrong thing.' }
        }
    }

    $tag = "$Name-" + (Get-Date -Format 'yyyyMMdd-HHmmss')
    $csv = Join-Path $resultsDir "$tag.csv"
    if ($rows.Count -eq 0) { throw "No samples collected for $Name" }
    $rows | Export-Csv -Path $csv -NoTypeInformation -Encoding UTF8

    $steady = @($rows | Where-Object { $_.elapsed_s -ge $WarmupSec -and -not $_.online -and $_.discharge_mw -gt 0 })
    if ($steady.Count -eq 0) { $steady = @($rows | Where-Object { -not $_.online -and $_.discharge_mw -gt 0 }) }
    if ($steady.Count -eq 0) { throw "No on-battery discharge samples for $Name (plugged in?)" }

    $vals = @($steady | ForEach-Object { $_.discharge_mw / 1000.0 })
    $ws = Get-Stats $vals
    $dur = ($steady[-1].elapsed_s - $steady[0].elapsed_s) / 60.0
    if ($dur -le 0) { $dur = $Minutes }
    $energyWh = $ws.mean * ($dur / 60.0)

    $cpu = Get-Stats @($steady | Where-Object { $null -ne $_.cpu_pct } | ForEach-Object { [double]$_.cpu_pct })
    $perf = Get-Stats @($steady | Where-Object { $null -ne $_.perf_pct } | ForEach-Object { [double]$_.perf_pct })
    $cap = Get-Stats @($steady | Where-Object { $null -ne $_.cpu_cap_pct } | ForEach-Object { [double]$_.cpu_cap_pct })
    $mem = Get-Stats @($steady | Where-Object { $null -ne $_.mem_free_mb } | ForEach-Object { [double]$_.mem_free_mb })
    $disk = Get-Stats @($steady | Where-Object { $null -ne $_.disk_mbs } | ForEach-Object { [double]$_.disk_mbs })
    $net = Get-Stats @($steady | Where-Object { $null -ne $_.net_mbps } | ForEach-Object { [double]$_.net_mbps })
    $temp = Get-Stats @($steady | Where-Object { $null -ne $_.temp_c } | ForEach-Object { [double]$_.temp_c })
    $frozen = Get-Stats @($steady | ForEach-Object { [double]$_.frozen })
    $pcts = @($rows | Where-Object { $null -ne $_.battery_pct } | ForEach-Object { [double]$_.battery_pct })

    # Energy-based stats: fit capacity_mwh over elapsed minutes, project runtime.
    $capSeries = @($steady | Where-Object { $null -ne $_.capacity_mwh } | ForEach-Object { [double]$_.capacity_mwh })
    $timeSeries = @($steady | Where-Object { $null -ne $_.capacity_mwh } | ForEach-Object { [double]$_.elapsed_s / 60.0 })
    $meanCapMwh = if ($capSeries.Count -gt 0) { ($capSeries | Measure-Object -Average).Average } else { $null }
    $runtimeH = if ($null -ne $meanCapMwh -and $ws.mean -gt 0) { [math]::Round(($meanCapMwh / 1000.0) / $ws.mean, 2) } else { $null }
    $slopeMwMin = if ($capSeries.Count -ge 3) { Get-Slope $timeSeries $capSeries } else { $null }
    # slope is mWh per min; convert to mW: * 60. Negative slope = draining.
    $fitWatts = if ($null -ne $slopeMwMin) { [math]::Round((-$slopeMwMin * 60.0) / 1000.0, 2) } else { $null }
    $startPct = if ($pcts.Count -gt 0) { $pcts[0] } else { $null }
    $endPct = if ($pcts.Count -gt 0) { $pcts[-1] } else { $null }
    $drainPctHr = $null
    if ($null -ne $startPct -and $null -ne $endPct -and $dur -gt 0) {
        $drainPctHr = [math]::Round(($startPct - $endPct) / ($dur / 60.0), 2)
    }

    $summary = [pscustomobject]@{
        arm            = $Name
        minutes        = [math]::Round($dur, 2)
        samples        = $ws.n
        mean_w         = $ws.mean
        median_w       = $ws.median
        sd_w           = $ws.sd
        ci95_w         = $ws.ci95
        p10_w          = $ws.p10
        p90_w          = $ws.p90
        min_w          = $ws.min
        max_w          = $ws.max
        energy_wh      = [math]::Round($energyWh, 3)
        fit_watts      = $fitWatts
        drain_pct_hr   = $drainPctHr
        runtime_h      = $runtimeH
        cpu_pct        = if ($cpu) { $cpu.mean } else { $null }
        cpu_sd         = if ($cpu) { $cpu.sd } else { $null }
        cpu_max        = if ($cpu) { $cpu.max } else { $null }
        perf_pct       = if ($perf) { $perf.mean } else { $null }
        cpu_cap_pct    = if ($cap) { $cap.mean } else { $null }
        mem_free_mb    = if ($mem) { $mem.mean } else { $null }
        mem_min_mb     = if ($mem) { $mem.min } else { $null }
        disk_mbs       = if ($disk) { $disk.mean } else { $null }
        net_mbps       = if ($net) { $net.mean } else { $null }
        temp_c         = if ($temp) { $temp.mean } else { $null }
        temp_max_c     = if ($temp) { $temp.max } else { $null }
        frozen_mean    = if ($frozen) { $frozen.mean } else { $null }
        frozen_max     = if ($frozen) { $frozen.max } else { $null }
        start_pct      = $startPct
        end_pct        = $endPct
        csv            = $csv
    }
    $summary | ConvertTo-Json -Depth 4 | Set-Content -Path (Join-Path $resultsDir "$tag.summary.json") -Encoding UTF8
    Write-Host ("  Result: mean {0} W +/-{1} (sd {2}) | median {3} W | CPU {4}% | cap {5}% | perf {6}% | frozen {7}" -f `
        (Get-Fmt $summary.mean_w), (Get-Fmt $summary.ci95_w), (Get-Fmt $summary.sd_w), (Get-Fmt $summary.median_w), `
        (Get-Fmt $summary.cpu_pct '0.0'), (Get-Fmt $summary.cpu_cap_pct '0'), (Get-Fmt $summary.perf_pct '0.0'), (Get-Fmt $summary.frozen_mean '0.0'))
    if ($null -ne $temp) { Write-Host ("  Thermal: mean {0} C | max {1} C" -f (Get-Fmt $summary.temp_c '0.0'), (Get-Fmt $summary.temp_max_c '0.0')) }
    Write-Host "  CSV: $csv"
    return $summary
}

# --- Markdown report -------------------------------------------------------
function Write-Report {
    param([string]$SessionsCsv, [string]$ReportPath)
    if (-not (Test-Path $SessionsCsv)) { return }
    $all = @(Import-Csv $SessionsCsv)
    if ($all.Count -eq 0) { return }
    $n = $all.Count

    $baseW = @($all | ForEach-Object { [double]$_.baseline_w })
    $comaW = @($all | ForEach-Object { [double]$_.coma_w })
    $delW = @($all | ForEach-Object { [double]$_.delta_w })
    $baseStats = Get-Stats $baseW
    $comaStats = Get-Stats $comaW
    $delStats = Get-Stats $delW
    $savedPct = 100.0 * $delStats.mean / $baseStats.mean
    $tStat = $null; $significant = $false
    if ($n -gt 1 -and $delStats.sd -gt 0) {
        $tStat = $delStats.mean / ($delStats.sd / [math]::Sqrt($n))
        $crit = Get-TCrit ($n - 1)
        $significant = [math]::Abs($tStat) -gt $crit
    }

    $lines = New-Object System.Collections.Generic.List[string]
    $lines.Add('# Clamshell Benchmark Report')
    $lines.Add('')
    $lines.Add("_Generated $(Get-Date -Format 'yyyy-MM-dd HH:mm') - $n paired session(s), $($all[0].minutes_arm) min per arm, counterbalanced AB/BA order, warmup excluded._")
    $lines.Add('')

    if ($n -ge 1) {
        $headline = ("**Coma Mode cut average battery draw from {0} W to {1} W - a {2} W ({3}%) reduction**" -f `
            (Get-Fmt $baseStats.mean), (Get-Fmt $comaStats.mean), (Get-Fmt $delStats.mean), (Get-Fmt $savedPct '0.0'))
        if ($n -gt 1) { $headline += (" (95% CI +/- {0} W)" -f (Get-Fmt $delStats.ci95)) }
        if ($significant) {
            $headline += (" - statistically significant (paired t = {0}, df = {1}, 2-sided 95% critical = {2})." -f `
                (Get-Fmt $tStat), ($n - 1), (Get-Fmt (Get-TCrit ($n - 1)) '0.000'))
        } elseif ($n -gt 1) {
            $headline += (" - not yet significant at 95% (paired t = {0}, df = {1}, critical = {2})." -f `
                (Get-Fmt $tStat), ($n - 1), (Get-Fmt (Get-TCrit ($n - 1)) '0.000'))
        } else { $headline += '.' }
        $lines.Add($headline)
        $lines.Add('')
    }

    $lines.Add('## Sessions')
    $lines.Add('')
    $lines.Add('| # | Order | Start % | Baseline (W) | Coma (W) | Saved (W) | Saved % | Est. runtime base (h) | Est. runtime coma (h) | Runtime gain |')
    $lines.Add('| :-: | :-: | :-: | --: | --: | --: | --: | --: | --: | --: |')
    foreach ($s in $all) {
        $gain = ''
        if ($s.runtime_gain_pct) { $gain = (Get-Fmt ([double]$s.runtime_gain_pct) '0.0') + '%' }
        $lines.Add(("| {0} | {1} | {2} | {3} | {4} | {5} | {6}% | {7} | {8} | {9} |" -f `
            $s.session, $s.order, (Get-Fmt $s.baseline_pct '0'), (Get-Fmt $s.baseline_w), (Get-Fmt $s.coma_w), `
            (Get-Fmt $s.delta_w), (Get-Fmt $s.saved_pct '0.0'), (Get-Fmt $s.baseline_runtime_h '0.00'), `
            (Get-Fmt $s.coma_runtime_h '0.00'), $gain))
    }
    $avgBaseRt = @($all | Where-Object { $_.baseline_runtime_h } | ForEach-Object { [double]$_.baseline_runtime_h })
    $avgComaRt = @($all | Where-Object { $_.coma_runtime_h } | ForEach-Object { [double]$_.coma_runtime_h })
    $avgBaseRtV = if ($avgBaseRt.Count -gt 0) { ($avgBaseRt | Measure-Object -Average).Average } else { $null }
    $avgComaRtV = if ($avgComaRt.Count -gt 0) { ($avgComaRt | Measure-Object -Average).Average } else { $null }
    $avgRtGain = if ($null -ne $avgBaseRtV -and $avgBaseRtV -gt 0) { [math]::Round(100 * ($avgComaRtV - $avgBaseRtV) / $avgBaseRtV, 1) } else { $null }
    $avgStartPct = @($all | Where-Object { $_.baseline_pct } | ForEach-Object { [double]$_.baseline_pct })
    $avgStartPctV = if ($avgStartPct.Count -gt 0) { Get-Fmt (($avgStartPct | Measure-Object -Average).Average) '0' } else { '' }
    $avgRtGainStr = if ($null -ne $avgRtGain) { (Get-Fmt $avgRtGain '0.0') + '%' } else { '' }
    $lines.Add(("| **avg** | | {0} | **{1}** | **{2}** | **{3}** | **{4}%** | **{5}** | **{6}** | **{7}** |" -f `
        $avgStartPctV, (Get-Fmt $baseStats.mean), (Get-Fmt $comaStats.mean), (Get-Fmt $delStats.mean), (Get-Fmt $savedPct '0.0'), `
        (Get-Fmt $avgBaseRtV), (Get-Fmt $avgComaRtV), $avgRtGainStr))
    $lines.Add('')

    $lines.Add('## Metric comparison (session averages)')
    $lines.Add('')
    $lines.Add('| Metric | Baseline | Coma Mode | Change |')
    $lines.Add('| :--- | --: | --: | --: |')
    $metricRows = @(
        @{ label = 'Battery draw, mean (W)'; b = 'baseline_w'; c = 'coma_w'; fmt = '0.00'; better = 'lower' },
        @{ label = 'Battery draw, 95% CI +/- (W)'; b = 'baseline_w_ci95'; c = 'coma_w_ci95'; fmt = '0.00'; better = 'none'; nochange = $true },
        @{ label = 'CPU load (%)'; b = 'baseline_cpu_pct'; c = 'coma_cpu_pct'; fmt = '0.0'; better = 'lower' },
        @{ label = 'CPU cap (%)'; b = 'baseline_cap_pct'; c = 'coma_cap_pct'; fmt = '0'; better = 'info' },
        @{ label = 'CPU performance / turbo (%)'; b = 'baseline_perf_pct'; c = 'coma_perf_pct'; fmt = '0.0'; better = 'lower' },
        @{ label = 'CPU package temp (C)'; b = 'baseline_temp_c'; c = 'coma_temp_c'; fmt = '0.0'; better = 'lower' },
        @{ label = 'Available memory (MB)'; b = 'baseline_mem_free_mb'; c = 'coma_mem_free_mb'; fmt = '0'; better = 'higher' },
        @{ label = 'Disk throughput (MB/s)'; b = 'baseline_disk_mbs'; c = 'coma_disk_mbs'; fmt = '0.00'; better = 'lower' },
        @{ label = 'Network throughput (Mbps)'; b = 'baseline_net_mbps'; c = 'coma_net_mbps'; fmt = '0.000'; better = 'lower' },
        @{ label = 'Frozen processes'; b = 'baseline_frozen'; c = 'coma_frozen'; fmt = '0.0'; better = 'info' },
        @{ label = 'Energy used per arm (Wh)'; b = 'baseline_energy_wh'; c = 'coma_energy_wh'; fmt = '0.000'; better = 'lower' },
        @{ label = 'Projected runtime (h)'; b = 'baseline_runtime_h'; c = 'coma_runtime_h'; fmt = '0.00'; better = 'higher' }
    )
    foreach ($m in $metricRows) {
        $bv = @()
        $cv = @()
        foreach ($s in $all) {
            $bRaw = $s.PSObject.Properties[$m.b].Value
            $cRaw = $s.PSObject.Properties[$m.c].Value
            if ($null -ne $bRaw -and "$bRaw" -ne '') { $bv += [double]$bRaw }
            if ($null -ne $cRaw -and "$cRaw" -ne '') { $cv += [double]$cRaw }
        }
        $bAvg = if ($bv.Count -gt 0) { ($bv | Measure-Object -Average).Average } else { $null }
        $cAvg = if ($cv.Count -gt 0) { ($cv | Measure-Object -Average).Average } else { $null }
        $change = ''
        if (-not $m.ContainsKey('nochange') -and $null -ne $bAvg -and $null -ne $cAvg -and $bAvg -ne 0) {
            $pct = 100.0 * ($cAvg - $bAvg) / [math]::Abs($bAvg)
            $change = (Get-Fmt $pct '0.0') + '%'
        }
        $lines.Add(("| {0} | {1} | {2} | {3} |" -f $m.label, (Get-Fmt $bAvg $m.fmt), (Get-Fmt $cAvg $m.fmt), $change))
    }
    $lines.Add('')

    # Order-effect check and battery-level correlation.
    $ab = @($all | Where-Object { $_.order -eq 'ab' } | ForEach-Object { [double]$_.delta_w })
    $ba = @($all | Where-Object { $_.order -eq 'ba' } | ForEach-Object { [double]$_.delta_w })
    $lines.Add('## Robustness checks')
    $lines.Add('')
    if ($ab.Count -gt 0 -or $ba.Count -gt 0) {
        $abStr = if ($ab.Count -gt 0) { "{0} W (n={1})" -f (Get-Fmt (($ab | Measure-Object -Average).Average)), $ab.Count } else { 'no sessions yet' }
        $baStr = if ($ba.Count -gt 0) { "{0} W (n={1})" -f (Get-Fmt (($ba | Measure-Object -Average).Average)), $ba.Count } else { 'no sessions yet' }
        $lines.Add(("- **Order counterbalance:** baseline-first (AB) saved $abStr; coma-first (BA) saved $baStr."))
    }
    $battPairs = @($all | Where-Object { $_.baseline_pct -and $_.delta_w })
    if ($battPairs.Count -ge 3) {
        $r = Get-Pearson @($battPairs | ForEach-Object { [double]$_.baseline_pct }) @($battPairs | ForEach-Object { [double]$_.delta_w })
        if ($null -ne $r) {
            $lines.Add(("- **Battery-level correlation:** r = {0} between start battery % and watts saved (near 0 means the result is not just battery-level drift)." -f (Get-Fmt $r '0.00')))
        }
    }
    $tStatStr = if ($null -ne $tStat) { Get-Fmt $tStat '0.00' } else { 'n/a' }
    $sigStr = if ($significant) { 'significant' } elseif ($n -gt 1) { 'not yet significant' } else { 'need >= 2 sessions' }
    $lines.Add(("- **Statistical test:** paired t = {0}, df = {1}, 95% critical = {2} ({3})." -f `
        $tStatStr, ($n - 1), (Get-Fmt (Get-TCrit ($n - 1)) '0.000'), $sigStr))
    $lines.Add('')
    $lines.Add('_Method: battery discharge sampled from `root\wmi\BatteryStatus` every few seconds on battery only; a warmup window at the start of each arm is excluded; screen off after 1 min, sleep disabled during the test; Coma Mode entered with `coma enter --live --offline` and thawed afterwards. Power is in watts (mW / 1000). Runtime projection = remaining battery Wh / mean draw._')
    $lines.Add('')
    Set-Content -Path $ReportPath -Value ($lines -join "`n") -Encoding UTF8
}

# --- Preconditions & optional power tweaks --------------------------------
$first = Get-BatterySample
if ($first.PowerOnline) { throw 'Laptop is plugged in. Unplug it - this test measures battery drain.' }

$oldMonitor = $null; $oldStandby = $null
if (-not $NoPowerTweaks) {
    $oldMonitor = Get-PowerSettingMinutes 'SUB_VIDEO' 'VIDEOIDLE'
    $oldStandby = Get-PowerSettingMinutes 'SUB_SLEEP' 'STANDBYIDLE'
    Write-Host "Power tweaks: screen off after 1 min, no sleep on battery (was monitor=$oldMonitor min, sleep=$oldStandby min)"
    & powercfg /change monitor-timeout-dc 1
    & powercfg /change standby-timeout-dc 0
}

$sessionsCsv = Join-Path $resultsDir 'sessions.csv'
$reportPath = Join-Path $resultsDir 'report.md'
$priorSessions = @()
if (Test-Path $sessionsCsv) { $priorSessions = @(Import-Csv $sessionsCsv) }
$sessionNumber = $priorSessions.Count + 1

# Counterbalance: odd sessions baseline -> coma (ab), even sessions coma -> baseline (ba).
$effectiveOrder = $Order
if ($Arm -eq 'both' -and $Order -eq 'auto') {
    $effectiveOrder = if ($sessionNumber % 2 -eq 1) { 'ab' } else { 'ba' }
}
if ($Arm -eq 'both') {
    Write-Host "Session #$sessionNumber (order: $effectiveOrder - $(if ($effectiveOrder -eq 'ab') { 'baseline then coma' } else { 'coma then baseline' }))"
}

$summaries = @()
try {
    if ($Arm -eq 'both' -and $effectiveOrder -eq 'ab') {
        $summaries += Invoke-Arm -Name 'baseline' -Minutes $MinutesPerArm -SessionNumber $sessionNumber
        $summaries += Invoke-Arm -Name 'coma' -Minutes $MinutesPerArm -SessionNumber $sessionNumber
    }
    elseif ($Arm -eq 'both' -and $effectiveOrder -eq 'ba') {
        $summaries += Invoke-Arm -Name 'coma' -Minutes $MinutesPerArm -SessionNumber $sessionNumber
        $summaries += Invoke-Arm -Name 'baseline' -Minutes $MinutesPerArm -SessionNumber $sessionNumber
    }
    elseif ($Arm -eq 'baseline') {
        $summaries += Invoke-Arm -Name 'baseline' -Minutes $MinutesPerArm -SessionNumber $sessionNumber
    }
    elseif ($Arm -eq 'coma') {
        $summaries += Invoke-Arm -Name 'coma' -Minutes $MinutesPerArm -SessionNumber $sessionNumber
    }
}
finally {
    if (-not $NoPowerTweaks -and $null -ne $oldMonitor) {
        & powercfg /change monitor-timeout-dc $oldMonitor
        & powercfg /change standby-timeout-dc $oldStandby
    }
    # Safety: never leave the laptop in coma after the bench.
    $st = Get-ComaStatus
    if ($st -and $st.mode -ne 'normal') { $null = Invoke-Thaw }
}

Write-Host ''
Write-Host '=== Session result ==='
$summaries | Format-Table arm, minutes, samples, mean_w, sd_w, ci95_w, median_w, p10_w, p90_w, energy_wh, runtime_h -AutoSize | Out-Host
Write-Host '--- System telemetry ---'
$summaries | Format-Table arm, cpu_pct, cpu_max, cpu_cap_pct, perf_pct, temp_c, temp_max_c, mem_free_mb, disk_mbs, net_mbps, frozen_mean, start_pct, end_pct -AutoSize | Out-Host

$base = $summaries | Where-Object { $_.arm -eq 'baseline' } | Select-Object -First 1
$comaS = $summaries | Where-Object { $_.arm -eq 'coma' } | Select-Object -First 1
if ($base -and $comaS) {
    $delta = [math]::Round($base.mean_w - $comaS.mean_w, 2)
    $saved = [math]::Round((1 - $comaS.mean_w / $base.mean_w) * 100, 1)
    $runtimeGain = $null
    if ($base.runtime_h -and $comaS.runtime_h -and $base.runtime_h -gt 0) {
        $runtimeGain = [math]::Round((($comaS.runtime_h - $base.runtime_h) / $base.runtime_h) * 100, 1)
    }
    $row = [pscustomobject]@{
        session             = $sessionNumber
        finished            = (Get-Date).ToString('o')
        order               = $effectiveOrder
        minutes_arm         = $MinutesPerArm
        baseline_w          = $base.mean_w
        coma_w              = $comaS.mean_w
        delta_w             = $delta
        saved_pct           = $saved
        baseline_w_ci95     = $base.ci95_w
        coma_w_ci95         = $comaS.ci95_w
        baseline_cpu_pct    = $base.cpu_pct
        coma_cpu_pct        = $comaS.cpu_pct
        baseline_cap_pct    = $base.cpu_cap_pct
        coma_cap_pct        = $comaS.cpu_cap_pct
        baseline_perf_pct   = $base.perf_pct
        coma_perf_pct       = $comaS.perf_pct
        baseline_temp_c     = $base.temp_c
        coma_temp_c         = $comaS.temp_c
        baseline_mem_free_mb = $base.mem_free_mb
        coma_mem_free_mb    = $comaS.mem_free_mb
        baseline_disk_mbs   = $base.disk_mbs
        coma_disk_mbs       = $comaS.disk_mbs
        baseline_net_mbps   = $base.net_mbps
        coma_net_mbps       = $comaS.net_mbps
        baseline_frozen     = $base.frozen_mean
        coma_frozen         = $comaS.frozen_mean
        baseline_energy_wh  = $base.energy_wh
        coma_energy_wh      = $comaS.energy_wh
        baseline_runtime_h  = $base.runtime_h
        coma_runtime_h      = $comaS.runtime_h
        runtime_gain_pct    = $runtimeGain
        baseline_pct        = $base.start_pct
        coma_pct            = $comaS.start_pct
        baseline_csv        = $base.csv
        coma_csv            = $comaS.csv
    }
    $row | Export-Csv -Path $sessionsCsv -NoTypeInformation -Append -Encoding UTF8
    Write-Host ("This session: Coma {0} W vs baseline {1} W -> saved {2} W ({3}%)." -f $comaS.mean_w, $base.mean_w, $delta, $saved)
}

if (Test-Path $sessionsCsv) {
    $all = @(Import-Csv $sessionsCsv)
    if ($all.Count -gt 0) {
        $baseStats = Get-Stats @($all | ForEach-Object { [double]$_.baseline_w })
        $comaStats = Get-Stats @($all | ForEach-Object { [double]$_.coma_w })
        $delStats = Get-Stats @($all | ForEach-Object { [double]$_.delta_w })
        $n = $all.Count
        Write-Host ''
        Write-Host "=== Cumulative ($n session$(if ($n -ne 1) { 's' })) ==="
        $all | Format-Table session, order, baseline_w, coma_w, delta_w, saved_pct, baseline_pct, coma_pct, baseline_runtime_h, coma_runtime_h -AutoSize | Out-Host
        $savedPct = 100.0 * $delStats.mean / $baseStats.mean
        Write-Host ("Average baseline: {0:N2} W | average coma: {1:N2} W | average saving: {2:N2} W ({3:N1}%)" -f $baseStats.mean, $comaStats.mean, $delStats.mean, $savedPct)
        if ($n -gt 1) {
            $tStat = $null
            if ($delStats.sd -gt 0) { $tStat = $delStats.mean / ($delStats.sd / [math]::Sqrt($n)) }
            Write-Host ("Paired delta: mean {0:N2} W, sd {1:N2} W, 95% CI +/- {2:N2} W (t = {3}, df = {4}, critical = {5})" -f `
                $delStats.mean, $delStats.sd, $delStats.ci95, (Get-Fmt $tStat '0.00'), ($n - 1), (Get-Fmt (Get-TCrit ($n - 1)) '0.000'))
        }
        Write-Report -SessionsCsv $sessionsCsv -ReportPath $reportPath
        if ($n -lt 6) { Write-Host ("Sessions so far: $n/6 - run again later (order will alternate automatically).") }
        else { Write-Host 'All 6 sessions collected.' }
        Write-Host "Report: $reportPath"
    }
}
$summaries | ConvertTo-Json -Depth 4 | Set-Content -Path (Join-Path $resultsDir 'last-summary.json') -Encoding UTF8
