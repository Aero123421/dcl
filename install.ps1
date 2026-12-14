# Windows PowerShell 5.1 or PowerShell 7. No administrator rights needed.
param(
    [ValidateSet('install', 'update', 'uninstall')]
    [string]$Action = 'install',
    [string]$InstallDir = "$env:LOCALAPPDATA\Programs\dcl\bin",
    [string]$Version
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
if ($env:OS -ne 'Windows_NT') { throw 'Use install.sh on macOS or Linux.' }
if ($InstallDir -notmatch '^[A-Za-z]:[\\/]') { throw 'Use an absolute drive path for -InstallDir.' }
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
$bin = Join-Path $InstallDir 'dcl.exe'
$receipt = Join-Path $InstallDir '.dcl-install.sha256'

function Get-DclDigest([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    try {
        $sha = [Security.Cryptography.SHA256]::Create()
        try { return [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '') }
        finally { $sha.Dispose() }
    } finally {
        $stream.Dispose()
    }
}

function Confirm-DclOwnership {
    foreach ($path in @($bin, $receipt)) {
        if (Test-Path -LiteralPath $path) {
            $item = Get-Item -Force -LiteralPath $path
            if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                throw "Refusing to modify directory or link at $path"
            }
        }
    }
    if ([IO.File]::Exists($bin)) {
        if (-not [IO.File]::Exists($receipt)) { throw "$bin is not managed by this installer." }
        $actual = (Get-DclDigest $bin)
        if ([IO.File]::ReadAllText($receipt).Trim() -ne "dcl $actual") {
            throw "$bin has changed. Leaving it untouched."
        }
    } elseif ([IO.File]::Exists($receipt)) {
        throw "Missing executable. Inspect $receipt before proceeding."
    }
}

Confirm-DclOwnership
if ($Action -eq 'uninstall') {
    if ($Version) { throw '-Version is only for installation.' }
    if (-not [IO.File]::Exists($bin)) {
        Write-Output "dcl is not installed in $InstallDir"
        return
    }
    [IO.File]::Delete($bin)
    [IO.File]::Delete($receipt)
    Write-Output "Removed $bin. Settings and models were kept."
    return
}

$cpu = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $cpu = $env:PROCESSOR_ARCHITEW6432 }
switch ($cpu) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { throw 'Expected a Windows x64 or ARM64 CPU.' }
}

if (-not $Version) {
    $Version = (Invoke-RestMethod -Uri 'https://api.github.com/repos/Aero123421/dcl/releases/latest').tag_name
}
if ($Version -notmatch '^v?([0-9]+\.[0-9]+\.[0-9]+)\z') { throw 'Expected version X.Y.Z.' }
$Version = $Matches[1]
$root = "dcl-$Version"
$url = "https://github.com/Aero123421/dcl/releases/download/v$Version/$root.zip"
$tmp = Join-Path $InstallDir ('.dcl.' + [guid]::NewGuid().ToString('N'))
$zip = Join-Path $tmp 'archive.zip'
$checksum = Join-Path $tmp 'checksum'
$exe = Join-Path $tmp 'dcl.exe'
$newReceipt = Join-Path $tmp 'receipt'
[void][IO.Directory]::CreateDirectory($tmp)
try {
    Write-Output "Downloading dcl $Version (windows-$arch)..."
    Invoke-WebRequest -UseBasicParsing -Uri "$url.sha256" -OutFile $checksum
    $parts = [IO.File]::ReadAllText($checksum).Trim() -split '\s+'
    if ($parts.Length -ne 2 -or $parts[1] -ne "$root.zip") { throw 'Invalid checksum file.' }
    Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zip
    if ((Get-DclDigest $zip) -ne $parts[0]) {
        throw 'Archive SHA-256 mismatch.'
    }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $archive = [IO.Compression.ZipFile]::OpenRead($zip)
    try {
        $entry = $archive.GetEntry("$root/bin/windows-$arch/dcl.exe")
        if (-not $entry -or $entry.Length -eq 0) { throw 'Missing executable in release.' }
        [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $exe)
    } finally {
        $archive.Dispose()
    }
    $digest = (Get-DclDigest $exe)
    [IO.File]::WriteAllText($newReceipt, "dcl $digest")
    Confirm-DclOwnership
    if ([IO.File]::Exists($bin)) {
        $backup = Join-Path $tmp 'previous'
        [IO.File]::Replace($exe, $bin, $backup)
        try {
            [IO.File]::Replace($newReceipt, $receipt, (Join-Path $tmp 'previous-receipt'))
        } catch {
            [IO.File]::Copy($backup, $bin, $true)
            throw
        }
    } else {
        [IO.File]::Move($exe, $bin)
        try { [IO.File]::Move($newReceipt, $receipt) }
        catch { [IO.File]::Delete($bin); throw }
    }
    Write-Output "Installed dcl $Version at $bin"
    if (($env:Path -split ';') -notcontains $InstallDir) {
        Write-Output 'Add this directory to PATH, or run the executable directly:'
        Write-Output ("& '" + $bin.Replace("'", "''") + "' version")
    } else {
        Write-Output 'Run: dcl version'
    }
} finally {
    Remove-Item -LiteralPath $tmp -Recurse -Force
}
