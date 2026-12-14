# nv installer for Windows — https://github.com/gabrielmsilva00/nv
# Usage:
#   irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1 | iex
param(
    [string]$Version = "",
    [string]$InstallDir = "$env:LOCALAPPDATA\Programs\nv",
    [switch]$NoModifyPath
)

$ErrorActionPreference = "Stop"
$Repo = "gabrielmsilva00/nv"

$Arch = if ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq "Arm64") { "arm64" } else { "amd64" }

if (-not $Version) {
    Write-Host "Resolving latest nv release..." -ForegroundColor Cyan
    $Release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "nv-installer" }
    $Version = $Release.tag_name.TrimStart("v")
} else {
    $Version = $Version.TrimStart("v")
}

if (-not $Version) {
    throw "Could not resolve latest release for $Repo."
}

$Archive = "nv_${Version}_windows_${Arch}.zip"
$BaseUrl = "https://github.com/$Repo/releases/download/v${Version}"
$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("nv-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
    $ArchivePath = Join-Path $TmpDir $Archive
    $ChecksumsPath = Join-Path $TmpDir "checksums.txt"

    Write-Host "Downloading nv v$Version (windows/$Arch)..." -ForegroundColor Cyan
    Invoke-WebRequest -Uri "$BaseUrl/$Archive" -OutFile $ArchivePath
    Invoke-WebRequest -Uri "$BaseUrl/checksums.txt" -OutFile $ChecksumsPath

    $Expected = (Get-Content $ChecksumsPath | Where-Object { $_ -match "\s+\*?$([regex]::Escape($Archive))$" } | Select-Object -First 1)
    if (-not $Expected) {
        throw "Checksum entry for $Archive not found in checksums.txt"
    }
    $ExpectedHash = ($Expected -split "\s+")[0].ToLowerInvariant()
    $ActualHash = (Get-FileHash -Algorithm SHA256 -Path $ArchivePath).Hash.ToLowerInvariant()
    if ($ActualHash -ne $ExpectedHash) {
        throw "SHA-256 checksum mismatch for $Archive"
    }
    Write-Host "Verified SHA-256 checksum" -ForegroundColor Green

    Expand-Archive -Path $ArchivePath -DestinationPath $TmpDir -Force
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    Copy-Item -Path (Join-Path $TmpDir "nv.exe") -Destination (Join-Path $InstallDir "nv.exe") -Force

    if (-not $NoModifyPath) {
        $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
        if (-not $UserPath -or ($UserPath -split ";") -notcontains $InstallDir) {
            $NewPath = if ($UserPath) { "$UserPath;$InstallDir" } else { $InstallDir }
            [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
            Write-Host "Added $InstallDir to User PATH (restart terminal to pick up changes)." -ForegroundColor Yellow
        }
    }

    Write-Host "Installed nv v$Version to $(Join-Path $InstallDir 'nv.exe')" -ForegroundColor Green
    Write-Host "For cd-on-exit in PowerShell, add: Invoke-Expression ((nv --init pwsh) -join \"`n\") to `$PROFILE" -ForegroundColor Cyan
    Write-Host "`nDone! Run: nv" -ForegroundColor Green
} finally {
    Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}
