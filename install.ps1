# pqvolt installer for Windows (PowerShell 5.1 or later, no Git-bash needed).
# Downloads the PKCS#11 build from GitHub Releases, checks it against the
# release's SHA256SUMS and installs it. The Windows twin of install.sh.
#
# Usage (PowerShell):
#   irm https://raw.githubusercontent.com/pqvolt/pqvolt/dist/install.ps1 | iex
#
# Settings are environment variables, because `irm | iex` cannot pass
# parameters (PQVOLT_* wins over NVOLT_* when both are set):
#   $env:PQVOLT_TAG = 'dev'   install the rolling development build instead of
#                             the latest stable release. It is installed as
#                             pqvolt-dev.exe, without the nvolt.exe alias:
#                             `pqvolt-dev self-update` follows the dev builds,
#                             while pqvolt (and nvolt) follow releases. The
#                             install name is what self-update goes by.
#                             Any other value picks that release tag.
#   $env:PQVOLT_INSTALL_DIR = '<dir>'
#                             install somewhere other than
#                             %LOCALAPPDATA%\Programs\pqvolt
#
# The default folder is per user: no administrator rights, and
# `pqvolt self-update` can replace the binary there later. The installer adds
# it to your user PATH when it is not there yet. It also installs nvolt.exe, a
# copy of pqvolt.exe (symlinks need administrator rights or developer mode),
# so scripts and docs that call nvolt keep working.
#
# Keep this file ASCII: Windows PowerShell 5.1 reads a file without a BOM in
# the ANSI code page.

function Install-Pqvolt {
    [CmdletBinding()]
    param()

    $ErrorActionPreference = 'Stop'
    # Windows PowerShell's progress bar makes Invoke-WebRequest many times
    # slower; it also defaults to TLS 1.0 on older .NET settings.
    $oldProgress = $ProgressPreference
    $ProgressPreference = 'SilentlyContinue'
    $oldProtocol = [Net.ServicePointManager]::SecurityProtocol
    [Net.ServicePointManager]::SecurityProtocol = $oldProtocol -bor [Net.SecurityProtocolType]::Tls12

    $tmp = $null
    try {
        $cfg = Get-PqvoltConfig
        Write-PqvoltInfo 'Installing pqvolt...'
        $arch = Get-PqvoltArch
        Write-PqvoltInfo "Detected OS: windows, Architecture: $arch"

        $tmp = Join-Path ([IO.Path]::GetTempPath()) ('pqvolt-' + [Guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $tmp | Out-Null

        $asset = Get-PqvoltBinary -BaseUrl $cfg.BaseUrl -Arch $arch -Dir $tmp
        Test-PqvoltChecksum -BaseUrl $cfg.BaseUrl -Dir $tmp -Name $asset

        $installed = Install-PqvoltBinary -Source (Join-Path $tmp $asset) -Config $cfg
        Add-PqvoltPath -Dir $cfg.InstallDir

        if ($cfg.MakeAlias) {
            Write-PqvoltInfo 'pqvolt installed successfully (nvolt works too)!'
        } else {
            Write-PqvoltInfo "$($cfg.InstallName) installed successfully!"
        }
        # The version comes from the binary just installed, not from the
        # first pqvolt on PATH (that can be an older install).
        $version = 'unknown'
        try { $version = (& $installed --version 2>&1 | Out-String).Trim() } catch { }
        Write-PqvoltInfo "Version: $version"
        Test-PqvoltPathOrder -Name $cfg.InstallName -Installed $installed
    } finally {
        # Errors are thrown, never `exit`: under `irm | iex` that would close
        # the user's window. Nothing is installed before both checks pass.
        if ($tmp -and (Test-Path -LiteralPath $tmp)) {
            Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
        }
        $ProgressPreference = $oldProgress
        [Net.ServicePointManager]::SecurityProtocol = $oldProtocol
    }
}

function Write-PqvoltInfo([string]$Message) { Write-Host '[INFO] ' -ForegroundColor Green -NoNewline; Write-Host $Message }
function Write-PqvoltWarn([string]$Message) { Write-Host '[WARN] ' -ForegroundColor Yellow -NoNewline; Write-Host $Message }

function Get-PqvoltEnv([string]$Name) {
    $v = [Environment]::GetEnvironmentVariable("PQVOLT_$Name")
    if (-not $v) { $v = [Environment]::GetEnvironmentVariable("NVOLT_$Name") }
    return $v
}

function Get-PqvoltConfig {
    $repo = 'pqvolt/pqvolt'
    $tag = Get-PqvoltEnv 'TAG'
    if (-not $tag) { $tag = 'latest' }
    if ($tag -notmatch '^[A-Za-z0-9._-]+$') { throw "PQVOLT_TAG '$tag' is not a release tag" }
    if ($tag -eq 'latest') {
        # GitHub's /releases/latest/ resolves to the newest NON-prerelease
        # release (the rolling dev build is a prerelease).
        $base = "https://github.com/$repo/releases/latest/download"
    } else {
        $base = "https://github.com/$repo/releases/download/$tag"
    }
    $dir = Get-PqvoltEnv 'INSTALL_DIR'
    if (-not $dir) {
        if (-not $env:LOCALAPPDATA) { throw 'LOCALAPPDATA is not set: set PQVOLT_INSTALL_DIR' }
        $dir = Join-Path $env:LOCALAPPDATA 'Programs\pqvolt'
    }
    $dir = [IO.Path]::GetFullPath($dir)
    $dev = ($tag -eq 'dev')
    return [pscustomobject]@{
        Tag         = $tag
        BaseUrl     = $base
        InstallDir  = $dir
        InstallName = $(if ($dev) { 'pqvolt-dev' } else { 'pqvolt' })
        MakeAlias   = (-not $dev)
    }
}

# The machine's own architecture, not this PowerShell's: x64 PowerShell runs
# emulated on Windows on Arm, and then reports AMD64 in PROCESSOR_ARCHITECTURE.
function Get-PqvoltArch {
    $native = $null
    try {
        $native = (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment' -Name PROCESSOR_ARCHITECTURE).PROCESSOR_ARCHITECTURE
    } catch { }
    if (-not $native) { $native = $env:PROCESSOR_ARCHITEW6432 }
    if (-not $native) { $native = $env:PROCESSOR_ARCHITECTURE }
    return ConvertTo-PqvoltArch $native
}

function ConvertTo-PqvoltArch([string]$Name) {
    switch ($Name.ToUpperInvariant()) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw "Unsupported architecture: $Name (pqvolt ships windows-amd64 and windows-arm64)" }
    }
}

# Invoke-PqvoltDownload URL FILE: download URL to FILE over https and return
# the HTTP status code (0 when the request itself failed, after one retry:
# Windows PowerShell sometimes sees GitHub close the connection). Windows
# PowerShell and PowerShell 7 both refuse an https -> http redirect.
function Invoke-PqvoltDownload([string]$Url, [string]$OutFile) {
    if (-not $Url.StartsWith('https://')) { throw "Refusing a non-https download: $Url" }
    foreach ($try in 1, 2) {
        try {
            Invoke-WebRequest -Uri $Url -OutFile $OutFile -UseBasicParsing
            return 200
        } catch {
            Remove-Item -LiteralPath $OutFile -Force -ErrorAction SilentlyContinue
            $resp = $null
            if ($_.Exception.PSObject.Properties['Response']) { $resp = $_.Exception.Response }
            if ($resp -and $resp.PSObject.Properties['StatusCode'] -and [int]$resp.StatusCode -gt 0) { return [int]$resp.StatusCode }
        }
    }
    return 0
}

# Get-PqvoltBinary: download the release binary into DIR and return the name
# actually downloaded. Releases before the pqvolt rename only ship
# nvolt-windows-<arch>.exe: on a 404 for the pqvolt name, retry that.
function Get-PqvoltBinary([string]$BaseUrl, [string]$Arch, [string]$Dir) {
    foreach ($name in @("pqvolt-windows-$Arch.exe", "nvolt-windows-$Arch.exe")) {
        $url = "$BaseUrl/$name"
        Write-PqvoltInfo "Downloading $url..."
        $code = Invoke-PqvoltDownload $url (Join-Path $Dir $name)
        if ($code -eq 200) { return $name }
        if ($code -eq 404) { Write-PqvoltWarn "$name not found in this release"; continue }
        throw "Failed to download $url (HTTP $code)"
    }
    throw "Failed to download binary: no pqvolt or nvolt asset for windows-$Arch in this release"
}

# Test-PqvoltChecksum: verify DIR\NAME against the release's SHA256SUMS. Fails
# closed: no SHA256SUMS, no line for the file or a mismatch stop the install
# (a truncated download fails here too).
function Test-PqvoltChecksum([string]$BaseUrl, [string]$Dir, [string]$Name) {
    $sums = Join-Path $Dir 'SHA256SUMS'
    if (-not (Test-Path -LiteralPath $sums)) {
        $code = Invoke-PqvoltDownload "$BaseUrl/SHA256SUMS" $sums
        if ($code -ne 200) { throw 'Could not download SHA256SUMS: the download cannot be verified, not installing' }
    }
    # Exact file-name match: a prefix match would also pick up other lines.
    $want = $null
    foreach ($line in [IO.File]::ReadAllLines($sums)) {
        $parts = $line.Trim() -split '\s+', 2
        if ($parts.Count -ne 2) { continue }
        $file = $parts[1]
        if ($file.StartsWith('*')) { $file = $file.Substring(1) }
        if ($file -ceq $Name) { $want = $parts[0].ToLowerInvariant(); break }
    }
    if (-not $want) { throw "No checksum for $Name in SHA256SUMS" }
    Write-PqvoltInfo 'Verifying checksum...'
    $got = (Get-FileHash -LiteralPath (Join-Path $Dir $Name) -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($got -ne $want) { throw "Checksum verification failed for $Name" }
}

# Install-PqvoltBinary: install SOURCE as <InstallName>.exe (+ the nvolt.exe
# copy, not for pqvolt-dev) and return the installed path.
function Install-PqvoltBinary([string]$Source, $Config) {
    $dir = $Config.InstallDir
    if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Path $dir -Force | Out-Null }
    $target = Join-Path $dir "$($Config.InstallName).exe"
    Write-PqvoltInfo "Installing to $target..."
    try {
        Copy-Item -LiteralPath $Source -Destination $target -Force
    } catch {
        throw "Could not write $target ($($_.Exception.Message)). Close any running $($Config.InstallName), or pick a folder you can write with PQVOLT_INSTALL_DIR (an administrator PowerShell for a system folder)"
    }
    if (-not $Config.MakeAlias) {
        Write-PqvoltInfo "Installed as $($Config.InstallName).exe (dev build; no nvolt alias)"
        return $target
    }
    # The alias is a byte-identical copy: self-update replaces it together
    # with pqvolt.exe only while it is.
    $alias = Join-Path $dir 'nvolt.exe'
    try {
        Copy-Item -LiteralPath $target -Destination $alias -Force
    } catch {
        throw "Failed to create the nvolt alias $alias ($($_.Exception.Message))"
    }
    Write-PqvoltInfo "Created $alias (alias of pqvolt)"
    return $target
}

# Add-PqvoltPath: put DIR on the user PATH (registry, kept as REG_EXPAND_SZ
# with its %VARIABLES% unexpanded) and on this window's PATH.
function Add-PqvoltPath([string]$Dir) {
    $norm = $Dir.TrimEnd('\')
    $onSession = @($env:Path -split ';' | Where-Object { $_ -and ($_.TrimEnd('\') -ieq $norm) }).Count -gt 0
    if (-not $onSession) { $env:Path = "$norm;$env:Path" }

    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    if (-not $key) { Write-PqvoltWarn "Could not open the user environment: add $norm to your PATH yourself"; return }
    try {
        $raw = $key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $entries = @("$raw" -split ';' | Where-Object { $_ })
        foreach ($e in $entries) {
            if ([Environment]::ExpandEnvironmentVariables($e).TrimEnd('\') -ieq $norm) { return }
        }
        $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        if ($raw -and $key.GetValueKind('Path') -eq [Microsoft.Win32.RegistryValueKind]::String) {
            $kind = [Microsoft.Win32.RegistryValueKind]::String
        }
        $key.SetValue('Path', (@($entries) + $norm) -join ';', $kind)
        Send-PqvoltEnvChange
        Write-PqvoltInfo "Added $norm to your user PATH (new terminals see it; this window already does)"
    } finally {
        $key.Close()
    }
}

# Tell running programs (Explorer, new terminals) that the environment
# changed, as the System settings dialog does.
function Send-PqvoltEnvChange {
    try {
        if (-not ('PqvoltNative.Env' -as [type])) {
            Add-Type -Namespace PqvoltNative -Name Env -MemberDefinition @'
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
'@
        }
        $r = [UIntPtr]::Zero
        [void][PqvoltNative.Env]::SendMessageTimeout([IntPtr]0xffff, 0x1A, [UIntPtr]::Zero, 'Environment', 2, 2000, [ref]$r)
    } catch { }
}

function Test-PqvoltPathOrder([string]$Name, [string]$Installed) {
    $first = Get-Command "$Name.exe" -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (-not $first) {
        Write-PqvoltWarn "$Name installed but not found in PATH. Add $(Split-Path -Parent $Installed) to your PATH"
    } elseif ([IO.Path]::GetFullPath($first.Source) -ine [IO.Path]::GetFullPath($Installed)) {
        Write-PqvoltWarn "Another $Name comes first in PATH: $($first.Source). Run $Installed, or put $(Split-Path -Parent $Installed) before it in PATH"
    } else {
        Write-PqvoltInfo ''
        Write-PqvoltInfo "Get started by running: $Name --help"
    }
}

# PQVOLT_INSTALL_SOURCED=1 lets scripts/test-install.ps1 dot-source the
# functions without installing.
if ($env:PQVOLT_INSTALL_SOURCED -ne '1') {
    Install-Pqvolt
}
