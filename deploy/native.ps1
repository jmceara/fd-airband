<#
  Native SDR libraries on Windows: detection and installation with confirmation.
  Dot-sourced by fd-airband\deploy\run.ps1, the repository's run.ps1 and build.ps1.
  Everything comes from deps.json next to this file. Nothing is downloaded or installed
  without an explicit yes (y / s); without an interactive console it only reports.
  ASCII only: Windows PowerShell 5.1 reads this file as ANSI.

  Ported from SatWebReceiver run.ps1 (relicensed under Apache-2.0 by its author).
#>

$script:FdDeployDir = $PSScriptRoot

function Get-FdDeps {
    return (Get-Content -LiteralPath (Join-Path $script:FdDeployDir 'deps.json') -Raw | ConvertFrom-Json)
}

# The folder the receiver's loader searches first (fd-sdr/driver/native).
function Get-FdNativeDir {
    $sub = (Get-FdDeps).windows.native_subdir -replace '/', '\'
    return (Join-Path $env:LOCALAPPDATA $sub)
}

function Test-FdInteractive {
    return ([Environment]::UserInteractive -and -not [Console]::IsInputRedirected -and -not [Console]::IsOutputRedirected)
}

# Only an explicit yes counts; Enter means no.
function Request-FdYes {
    param([string]$Question)
    $answer = Read-Host "$Question [y/N, s = sim]"
    return ($answer -match '^\s*(y|yes|s|sim)\s*$')
}

# Find-FdLibrary returns the path of the first of $Names where the receiver would load it
# (native folder, <program dir>\native, program dir, system folder, PATH), or $null.
function Find-FdLibrary {
    param([string[]]$Names, [string]$ProgramDir = '', [string[]]$SearchDirs = $null)
    if ($null -eq $SearchDirs) {
        $SearchDirs = @()
        if ($env:LOCALAPPDATA) { $SearchDirs += (Get-FdNativeDir) }
        if ($ProgramDir) { $SearchDirs += (Join-Path $ProgramDir 'native'), $ProgramDir }
        if ($env:SystemRoot) { $SearchDirs += (Join-Path $env:SystemRoot 'System32') }
        $SearchDirs += @($env:Path -split ';')
    }
    foreach ($dir in $SearchDirs) {
        if (-not $dir) { continue }
        foreach ($name in $Names) {
            $candidate = $null
            try { $candidate = Join-Path $dir $name } catch { continue }
            if (Test-Path -LiteralPath $candidate -PathType Leaf) { return $candidate }
        }
    }
    return $null
}

# Install-FdLibrary downloads one library of deps.json, checks its SHA-256 and unpacks it into
# the native folder (no administrator rights). The caller has already received the yes.
function Install-FdLibrary {
    param([Parameter(Mandatory)][string]$Name, [string]$Destination = '', [string]$Archive = '')
    $library = (Get-FdDeps).windows.libraries.$Name
    if (-not $library) { throw "deps.json has no Windows library '$Name'" }
    if (-not $Destination) { $Destination = Get-FdNativeDir }
    $work = Join-Path ([IO.Path]::GetTempPath()) ('fd-native-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        $zip = Join-Path $work 'library.zip'
        if ($Archive) {
            Copy-Item -LiteralPath $Archive -Destination $zip
        } else {
            [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
            Invoke-WebRequest -Uri $library.url -OutFile $zip -UseBasicParsing
        }
        $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash
        if ($hash -ne $library.sha256) {
            throw "$Name`: the download does not match the expected SHA-256 (got $hash); nothing was installed"
        }
        $unpacked = Join-Path $work 'unpacked'
        Expand-Archive -LiteralPath $zip -DestinationPath $unpacked
        $source = Join-Path $unpacked ($library.folder -replace '/', '\')
        foreach ($file in $library.files) {
            if (-not (Test-Path -LiteralPath (Join-Path $source $file))) {
                throw "$Name`: $file is not in the archive; nothing was installed"
            }
        }
        New-Item -ItemType Directory -Force -Path $Destination | Out-Null
        Get-ChildItem -LiteralPath $source -File | Copy-Item -Destination $Destination -Force
    } finally {
        Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    }
    Write-Host "  installed in $Destination" -ForegroundColor Green
}

# Confirm-FdLibrary: present -> $true. Missing -> says so and, only on an interactive console,
# asks before downloading. Returns $false when the library stays missing; it never stops the
# caller (the receiver reports a missing driver by itself).
function Confirm-FdLibrary {
    param([Parameter(Mandatory)][string]$Name, [string]$ProgramDir = '', [switch]$DryRun)
    $library = (Get-FdDeps).windows.libraries.$Name
    $found = Find-FdLibrary -Names $library.files -ProgramDir $ProgramDir
    if ($found) {
        Write-Host "  [ok]       $Name ($found)"
        return $true
    }
    Write-Host "  [MISSING]  $($library.files -join ', ') - the $Name driver will not work" -ForegroundColor Yellow
    Write-Host "             $($library.label)"
    Write-Host "             download  $($library.url)"
    Write-Host "             SHA-256   $($library.sha256)"
    Write-Host "             into      $(Get-FdNativeDir) (no administrator rights)"
    if ($DryRun) {
        Write-Host '             (dry run) nothing is downloaded'
        return $false
    }
    if (-not (Test-FdInteractive)) {
        Write-Host '             no interactive console: nothing was installed (fd-airband\deploy\run.ps1 setup)'
        return $false
    }
    if (-not (Request-FdYes '             Download and install it now?')) {
        Write-Host '             not installed'
        return $false
    }
    try {
        Install-FdLibrary -Name $Name
    } catch {
        Write-Host "             installation failed: $($_.Exception.Message)" -ForegroundColor Red
        return $false
    }
    return $true
}

# The Windows driver bound to each plugged USB unit of the ids in deps.json ("vid:pid").
function Get-FdUsbUnits {
    param([Parameter(Mandatory)][string[]]$Ids)
    $units = @()
    if (-not (Get-Command Get-PnpDevice -ErrorAction SilentlyContinue)) { return $units }
    foreach ($id in $Ids) {
        $vendor, $product = $id -split ':'
        $pattern = "USB\VID_$($vendor.ToUpper())&PID_$($product.ToUpper())*"
        $found = @(Get-PnpDevice -PresentOnly -ErrorAction SilentlyContinue | Where-Object { $_.InstanceId -like $pattern })
        foreach ($device in $found) {
            $service = (Get-PnpDeviceProperty -InstanceId $device.InstanceId -KeyName 'DEVPKEY_Device_Service' -ErrorAction SilentlyContinue).Data
            $units += [pscustomobject]@{ InstanceId = $device.InstanceId; Name = $device.FriendlyName; Service = [string]$service }
        }
    }
    return $units
}
