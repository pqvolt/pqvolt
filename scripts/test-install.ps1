# Tests install.ps1's asset selection, checksum check, config and install
# steps with stubbed downloads (no network, never touches the user PATH).
# Run (Windows PowerShell 5.1 or PowerShell 7, on Windows):
#   powershell -NoProfile -ExecutionPolicy Bypass -File scripts/test-install.ps1
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

$env:PQVOLT_INSTALL_SOURCED = '1'
. (Join-Path $root 'install.ps1')
Remove-Item Env:PQVOLT_INSTALL_SOURCED
$realDownload = ${function:Invoke-PqvoltDownload}

$script:pass = 0
$script:fail = 0
function Check([string]$Name, [scriptblock]$Test) {
    $ok = $false
    try { $ok = [bool](& $Test) } catch { $ok = $false; $Name = "$Name ($($_.Exception.Message))" }
    if ($ok) { $script:pass++ } else { $script:fail++; Write-Host "FAIL $Name" }
}
function Throws([scriptblock]$Block) {
    try { & $Block | Out-Null; return $false } catch { return $true }
}
# The installer's own messages are noise here.
function Write-PqvoltInfo([string]$Message) { }
function Write-PqvoltWarn([string]$Message) { }
function Add-PqvoltPath([string]$Dir) { $script:pathAdded = $Dir }

function Get-Sha([string]$Text) {
    $sha = [Security.Cryptography.SHA256]::Create()
    $b = $sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($Text))
    return (($b | ForEach-Object { $_.ToString('x2') }) -join '')
}

# Fake release: $script:avail are the assets it serves (content "binary
# <name>"); $script:sums is ok, missing, bad, star or prefix; $script:errCode
# (when 0 or more) answers every request with that status instead.
function Invoke-PqvoltDownload([string]$Url, [string]$OutFile) {
    if ($script:errCode -ge 0) { return $script:errCode }
    $name = $Url.Substring($Url.LastIndexOf('/') + 1)
    if ($name -eq 'SHA256SUMS') {
        if ($script:sums -eq 'missing') { return 404 }
        $lines = foreach ($a in $script:avail) {
            $h = Get-Sha "binary $a"
            if ($script:sums -eq 'bad') { $h = Get-Sha 'other' }
            switch ($script:sums) {
                'star' { "$h *$a" }
                'prefix' { "$h  $a.extra" }
                default { "$h  $a" }
            }
        }
        [IO.File]::WriteAllText($OutFile, (($lines -join "`n") + "`n"))
        return 200
    }
    if ($script:avail -contains $name) {
        [IO.File]::WriteAllText($OutFile, "binary $name")
        return 200
    }
    return 404
}

function New-TempDir {
    $d = Join-Path ([IO.Path]::GetTempPath()) ('pqvolt-test-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $d | Out-Null
    return $d
}

# RunCase NAME AVAIL WANT [SUMS]: WANT is the asset Get-PqvoltBinary must pick
# and verify, or 'FAIL'.
function RunCase([string]$Name, [string[]]$Avail, [string]$Want, [string]$Sums = 'ok', [int]$ErrCode = -1) {
    $script:avail = $Avail; $script:sums = $Sums; $script:errCode = $ErrCode
    $dir = New-TempDir
    try {
        $got = $null
        try {
            $got = Get-PqvoltBinary -BaseUrl 'https://example.invalid/rel' -Arch 'amd64' -Dir $dir
            Test-PqvoltChecksum -BaseUrl 'https://example.invalid/rel' -Dir $dir -Name $got
        } catch { $got = 'FAIL' }
        Check "$Name (want $Want, got $got)" { $got -eq $Want }
    } finally {
        Remove-Item -LiteralPath $dir -Recurse -Force
    }
}

RunCase 'pqvolt asset' @('pqvolt-windows-amd64.exe', 'nvolt-windows-amd64.exe') 'pqvolt-windows-amd64.exe'
RunCase 'older release: nvolt only' @('nvolt-windows-amd64.exe') 'nvolt-windows-amd64.exe'
RunCase 'no asset for the arch' @('pqvolt-windows-arm64.exe') 'FAIL'
RunCase 'SHA256SUMS missing' @('pqvolt-windows-amd64.exe') 'FAIL' 'missing'
RunCase 'checksum mismatch' @('pqvolt-windows-amd64.exe') 'FAIL' 'bad'
RunCase 'binary-mode line (*name)' @('pqvolt-windows-amd64.exe') 'pqvolt-windows-amd64.exe' 'star'
RunCase 'only a longer name in SHA256SUMS' @('pqvolt-windows-amd64.exe') 'FAIL' 'prefix'
RunCase 'server error: no fallback' @('pqvolt-windows-amd64.exe') 'FAIL' 'ok' 500
RunCase 'request failed' @('pqvolt-windows-amd64.exe') 'FAIL' 'ok' 0
$script:errCode = -1

Check 'non-https download refused' { Throws { & $realDownload 'http://example.invalid/y' 'z' } }

Check 'AMD64 -> amd64' { (ConvertTo-PqvoltArch 'AMD64') -eq 'amd64' }
Check 'ARM64 -> arm64' { (ConvertTo-PqvoltArch 'ARM64') -eq 'arm64' }
Check 'x86 refused' { Throws { ConvertTo-PqvoltArch 'x86' } }
Check 'this machine has an arch' { (Get-PqvoltArch) -in @('amd64', 'arm64') }

# Config from the environment.
function WithEnv([hashtable]$Vars, [scriptblock]$Block) {
    $names = 'PQVOLT_TAG', 'NVOLT_TAG', 'PQVOLT_INSTALL_DIR', 'NVOLT_INSTALL_DIR'
    $saved = @{}
    foreach ($n in $names) { $saved[$n] = [Environment]::GetEnvironmentVariable($n); [Environment]::SetEnvironmentVariable($n, $null) }
    try {
        foreach ($k in $Vars.Keys) { [Environment]::SetEnvironmentVariable($k, $Vars[$k]) }
        return & $Block
    } finally {
        foreach ($n in $names) { [Environment]::SetEnvironmentVariable($n, $saved[$n]) }
    }
}
$c = WithEnv @{} { Get-PqvoltConfig }
Check 'default: latest release' { $c.BaseUrl -eq 'https://github.com/pqvolt/pqvolt/releases/latest/download' }
Check 'default: pqvolt with alias' { $c.InstallName -eq 'pqvolt' -and $c.MakeAlias }
Check 'default dir: LOCALAPPDATA\Programs\pqvolt' { $c.InstallDir -eq [IO.Path]::GetFullPath((Join-Path $env:LOCALAPPDATA 'Programs\pqvolt')) }
$c = WithEnv @{ PQVOLT_TAG = 'dev' } { Get-PqvoltConfig }
Check 'dev: pqvolt-dev, no alias' { $c.InstallName -eq 'pqvolt-dev' -and -not $c.MakeAlias }
Check 'dev: dev release URL' { $c.BaseUrl -eq 'https://github.com/pqvolt/pqvolt/releases/download/dev' }
$c = WithEnv @{ PQVOLT_TAG = 'v1.0.25.3-rc2'; NVOLT_TAG = 'dev' } { Get-PqvoltConfig }
Check 'PQVOLT_TAG wins over NVOLT_TAG' { $c.Tag -eq 'v1.0.25.3-rc2' -and $c.MakeAlias }
$c = WithEnv @{ NVOLT_TAG = 'dev'; NVOLT_INSTALL_DIR = 'C:\x\y' } { Get-PqvoltConfig }
Check 'NVOLT_* accepted' { $c.Tag -eq 'dev' -and $c.InstallDir -eq 'C:\x\y' }
Check 'tag with a slash refused' { Throws { WithEnv @{ PQVOLT_TAG = '../x' } { Get-PqvoltConfig } } }

# Install steps into a temp folder.
$dir = New-TempDir
try {
    $src = Join-Path $dir 'src.exe'
    [IO.File]::WriteAllText($src, 'binary one')
    $inst = Join-Path $dir 'bin'
    $cfg = [pscustomobject]@{ InstallDir = $inst; InstallName = 'pqvolt'; MakeAlias = $true }
    $p = Install-PqvoltBinary -Source $src -Config $cfg
    Check 'installs pqvolt.exe' { $p -eq (Join-Path $inst 'pqvolt.exe') -and (Test-Path -LiteralPath $p) }
    Check 'nvolt.exe is a byte-identical copy' {
        (Get-FileHash -LiteralPath (Join-Path $inst 'nvolt.exe')).Hash -eq (Get-FileHash -LiteralPath $p).Hash
    }
    [IO.File]::WriteAllText($src, 'binary two')
    $null = Install-PqvoltBinary -Source $src -Config $cfg
    Check 'reinstall replaces both' { [IO.File]::ReadAllText((Join-Path $inst 'nvolt.exe')) -eq 'binary two' }

    $dev = Join-Path $dir 'dev'
    $cfg = [pscustomobject]@{ InstallDir = $dev; InstallName = 'pqvolt-dev'; MakeAlias = $false }
    $p = Install-PqvoltBinary -Source $src -Config $cfg
    Check 'dev: pqvolt-dev.exe' { $p -eq (Join-Path $dev 'pqvolt-dev.exe') -and (Test-Path -LiteralPath $p) }
    Check 'dev: no nvolt.exe' { -not (Test-Path -LiteralPath (Join-Path $dev 'nvolt.exe')) }

    # Whole run with the fake release: installs, and a failure installs nothing.
    $script:avail = @('pqvolt-windows-amd64.exe', 'pqvolt-windows-arm64.exe'); $script:sums = 'ok'; $script:errCode = -1
    $e2e = Join-Path $dir 'e2e'
    WithEnv @{ PQVOLT_INSTALL_DIR = $e2e } { Install-Pqvolt *>$null }
    Check 'full run installs pqvolt.exe and nvolt.exe' { (Test-Path (Join-Path $e2e 'pqvolt.exe')) -and (Test-Path (Join-Path $e2e 'nvolt.exe')) }
    Check 'full run puts the folder on PATH' { $script:pathAdded -eq [IO.Path]::GetFullPath($e2e) }
    $script:sums = 'bad'
    $bad = Join-Path $dir 'bad'
    $threw = Throws { WithEnv @{ PQVOLT_INSTALL_DIR = $bad } { Install-Pqvolt *>$null } }
    Check 'checksum failure throws' { $threw }
    Check 'checksum failure installs nothing' { -not (Test-Path -LiteralPath $bad) }
} finally {
    Remove-Item -LiteralPath $dir -Recurse -Force
}

Write-Host "test-install.ps1: $script:pass passed, $script:fail failed"
if ($script:fail -ne 0) { exit 1 }
