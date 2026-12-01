<#
.SYNOPSIS
    Checks what the airband receiver needs on Windows x64, offers to install what is missing
    (always asking first) and starts it. Documentation: docs/en/installation.md.

.EXAMPLE
    .\run.ps1                      check, offer, start
.EXAMPLE
    .\run.ps1 check                check only; installs nothing; exit 1 if something required is missing
.EXAMPLE
    .\run.ps1 setup -With airspy   check and offer, do not start
.EXAMPLE
    .\run.ps1 run -- -listen :8091 arguments after -- go to the receiver

  ASCII only: Windows PowerShell 5.1 reads this file as ANSI.
  Ported from SatWebReceiver run.ps1 (relicensed under Apache-2.0 by its author).
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [ValidateSet('run', 'setup', 'check')]
    [string]$Command = 'run',
    [string]$Config = '',
    [ValidateSet('rtlsdr', 'airspy')]
    [string[]]$With = @(),
    [switch]$DryRun,
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$AppArgs = @()
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'native.ps1')

function Stop-WithError {
    param([string]$Message)
    [Console]::Error.WriteLine("error: $Message")
    exit 1
}

function Find-Receiver {
    $candidates = @(
        $env:AIRBAND_BIN,
        (Join-Path $PSScriptRoot 'fd-airband.exe'),
        (Join-Path $PSScriptRoot '..\fd-airband.exe'),
        (Join-Path $PSScriptRoot '..\bin\fd-airband-windows-amd64.exe')
    )
    foreach ($c in $candidates) {
        if ($c -and (Test-Path -LiteralPath $c -PathType Leaf)) { return (Resolve-Path -LiteralPath $c).Path }
    }
    return $null
}

if (-not [Environment]::Is64BitOperatingSystem) { Stop-WithError '32-bit Windows is not supported' }

$passThrough = @($AppArgs | Where-Object { $_ -ne '--' })
if (-not $Config) {
    for ($i = 0; $i + 1 -lt $passThrough.Count; $i++) {
        if ($passThrough[$i] -in '-config', '--config') { $Config = $passThrough[$i + 1] }
    }
}
if (-not $Config) {
    foreach ($c in @($env:AIRBAND_CONFIG, (Join-Path (Get-Location) 'airband.json'))) {
        if ($c -and (Test-Path -LiteralPath $c)) { $Config = $c; break }
    }
}
$configText = ''
if ($Config -and (Test-Path -LiteralPath $Config)) { $configText = Get-Content -LiteralPath $Config -Raw }

function Test-ConfigValue {
    param([string]$Key, [string]$Value)
    return ($configText -match ('"{0}"\s*:\s*"{1}"' -f $Key, $Value))
}

$deps = Get-FdDeps
$binary = Find-Receiver
$programDir = ''
if ($binary) { $programDir = Split-Path -Parent $binary }

$rtlUnits = @(Get-FdUsbUnits -Ids $deps.usb.rtlsdr)
$airspyUnits = @(Get-FdUsbUnits -Ids $deps.usb.airspy)
$needRtl = ($With -contains 'rtlsdr') -or $rtlUnits.Count -gt 0 -or (Test-ConfigValue 'driver' 'rtlsdr') -or
    ($configText -notmatch '"driver"\s*:')
$needAirspy = ($With -contains 'airspy') -or $airspyUnits.Count -gt 0 -or (Test-ConfigValue 'driver' 'airspy')

Write-Host "Dependency check (Windows x64$(if ($Config) { ", $Config" }))"
$missing = @()
$offer = ($Command -ne 'check')

foreach ($entry in @(@{ Name = 'rtlsdr'; Needed = $needRtl }, @{ Name = 'airspy'; Needed = $needAirspy })) {
    if (-not $entry.Needed) {
        Write-Host "  [optional] $($entry.Name): no unit plugged in or configured (-With $($entry.Name))"
        continue
    }
    $present = Confirm-FdLibrary -Name $entry.Name -ProgramDir $programDir -DryRun:($DryRun -or -not $offer)
    if (-not $present) { $missing += "$($entry.Name) library" }
}

# WinUSB: libusb can only open a dongle whose driver is WinUSB. Zadig changes it; that is a
# driver installation, so it is explained and left to the operator.
foreach ($kind in @(@{ Name = 'RTL-SDR'; Units = $rtlUnits }, @{ Name = 'Airspy'; Units = $airspyUnits })) {
    if ($kind.Units.Count -eq 0) { continue }
    if (@($kind.Units | Where-Object { $_.Service -ieq 'WinUSB' }).Count -gt 0) {
        Write-Host "  [ok]       $($kind.Name) uses the WinUSB driver"
        continue
    }
    Write-Host "  [MISSING]  $($kind.Name) is plugged in without the WinUSB driver" -ForegroundColor Yellow
    Write-Host '             1. run Zadig as administrator   2. Options > List All Devices'
    Write-Host "             3. pick the $($kind.Name) 'Bulk-In, Interface (Interface 0)' (check the USB ID)"
    Write-Host '             4. choose WinUSB, press Replace Driver, then replug the dongle'
    Write-Host "             $($deps.windows.zadig_url)"
    $missing += "$($kind.Name) WinUSB driver"
    if ($offer -and -not $DryRun -and (Test-FdInteractive) -and (Request-FdYes '             Open the Zadig page now?')) {
        Start-Process $deps.windows.zadig_url
    }
}

# The official libairspy build needs the Visual C++ runtime (the RTL-SDR Blog zip brings its own).
if ($needAirspy -and -not (Test-Path (Join-Path $env:SystemRoot 'System32\vcruntime140.dll'))) {
    Write-Host '  [MISSING]  Visual C++ runtime (vcruntime140.dll)' -ForegroundColor Yellow
    Write-Host "             $($deps.windows.vcredist_url)"
    $missing += 'Visual C++ runtime'
    if ($offer -and -not $DryRun -and (Test-FdInteractive) -and (Request-FdYes '             Open the download page now?')) {
        Start-Process $deps.windows.vcredist_url
    }
}

if (Test-ConfigValue 'driver' 'soapy') {
    if (Find-FdLibrary -Names @('SoapySDR.dll') -ProgramDir $programDir) {
        Write-Host '  [ok]       SoapySDR'
    } else {
        Write-Host "  [MISSING]  SoapySDR.dll: $($deps.windows.soapy_note)" -ForegroundColor Yellow
        $missing += 'SoapySDR'
    }
}

# Outputs: reported, never blocking (the receiver runs and the output shows its own error).
$needOpus = (Test-ConfigValue 'format' 'opus') -or ((Test-ConfigValue 'type' 'icecast') -and -not (Test-ConfigValue 'format' 'mp3'))
if (Find-FdLibrary -Names @('opus.dll', 'libopus-0.dll') -ProgramDir $programDir) {
    Write-Host '  [ok]       libopus'
} elseif ($needOpus) {
    Write-Host '  [MISSING]  opus.dll (Opus outputs): copy it next to the receiver (MSYS2: mingw-w64-x86_64-opus)' -ForegroundColor Yellow
} else {
    Write-Host '  [optional] libopus: needed only by Opus outputs'
}

if (Get-Command ffmpeg -ErrorAction SilentlyContinue) {
    Write-Host '  [ok]       ffmpeg'
} elseif (Test-ConfigValue 'format' 'mp3') {
    Write-Host '  [MISSING]  ffmpeg (MP3 recordings and MP3 Icecast streams)' -ForegroundColor Yellow
    if ($offer -and -not $DryRun -and (Test-FdInteractive) -and (Get-Command winget -ErrorAction SilentlyContinue) -and
        (Request-FdYes '             Install it with winget (Gyan.FFmpeg)?')) {
        & winget install --id Gyan.FFmpeg --exact --source winget
        $env:Path = [Environment]::GetEnvironmentVariable('Path', 'Machine') + ';' + [Environment]::GetEnvironmentVariable('Path', 'User')
    }
} else {
    Write-Host '  [optional] ffmpeg: needed only for MP3 recordings and MP3 Icecast streams'
}

if ($Command -eq 'check') {
    if ($missing.Count -gt 0) { exit 1 }
    exit 0
}
if ($missing.Count -gt 0) {
    Write-Host ''
    Write-Host "Still missing: $($missing -join ', ')" -ForegroundColor Yellow
    if ($Command -eq 'setup') { exit 1 }
    Write-Host 'The receiver starts anyway and shows the missing driver on its Devices tab.'
}
if ($Command -eq 'setup' -or $DryRun) { exit 0 }

if (-not $binary) {
    Stop-WithError 'receiver binary not found: put fd-airband.exe next to this script, set AIRBAND_BIN, or run .\build.ps1 -Target airband-win'
}
# For this session only: the loader already searches the native folder; this covers DLL dependencies.
$env:Path = "$(Get-FdNativeDir);$env:Path"
Write-Host ''
Write-Host "Starting $binary"
& $binary @passThrough
exit $LASTEXITCODE
