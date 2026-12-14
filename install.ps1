# nv installer & self-healer for Windows — https://github.com/gabrielmsilva00/nv
# Usage:
#   irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1 | iex
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/gabrielmsilva00/nv/main/install.ps1))) -Fix
param(
    [string]$Version = "",
    [string]$InstallDir = "$env:LOCALAPPDATA\Programs\nv",
    [switch]$Fix,
    [switch]$FromSource,
    [switch]$NoModifyPath,
    [switch]$NoShellHook
)

$ErrorActionPreference = "Stop"
$Tool = "nv"
$Repo = "gabrielmsilva00/nv"

switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    "Arm64" { $Arch = "arm64" }
    "X86"   { $Arch = "386" }
    default { $Arch = "amd64" }
}

if (-not $Version) {
    Write-Host "Resolving latest $Tool release..." -ForegroundColor Cyan
    try {
        $Release = Invoke-RestMethod -Uri "https://api.github.com/repos/$Repo/releases/latest" -Headers @{ "User-Agent" = "$Tool-installer" }
        $Version = $Release.tag_name.TrimStart("v")
    } catch {
        if (-not $Fix -and -not $FromSource) { throw }
    }
} else {
    $Version = $Version.TrimStart("v")
}

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("$Tool-install-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

function Install-FromSource {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        if ($Fix -and (Get-Command winget -ErrorAction SilentlyContinue)) {
            Write-Host "Installing Go via WinGet for native build..." -ForegroundColor Cyan
            winget install --id GoLang.Go --exact --source winget --accept-source-agreements --accept-package-agreements
        }
    }
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        throw "Go is required to build $Tool from source."
    }
    $SrcDir = Join-Path $TmpDir "src"
    if (Get-Command git -ErrorAction SilentlyContinue) {
        git clone --depth 1 "https://github.com/$Repo.git" $SrcDir
    } else {
        $ZipUrl = "https://github.com/$Repo/archive/refs/heads/main.zip"
        $ZipPath = Join-Path $TmpDir "src.zip"
        Invoke-WebRequest -Uri $ZipUrl -OutFile $ZipPath
        Expand-Archive -Path $ZipPath -DestinationPath $TmpDir -Force
        $SrcDir = (Get-ChildItem -Path $TmpDir -Directory -Filter "$Tool-*")[0].FullName
    }
    Push-Location $SrcDir
    try {
        $Ver = if ($Version) { $Version } else { "2.0.0" }
        New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
        go build -trimpath -ldflags "-s -w -X main.version=$Ver" -o (Join-Path $InstallDir "$Tool.exe") .
    } finally {
        Pop-Location
    }
}

try {
    $Installed = $false
    if (-not $FromSource -and $Version) {
        $Archive = "${Tool}_${Version}_windows_${Arch}.zip"
        $BaseUrl = "https://github.com/$Repo/releases/download/v${Version}"
        $ArchivePath = Join-Path $TmpDir $Archive
        $ChecksumsPath = Join-Path $TmpDir "checksums.txt"

        try {
            Write-Host "Downloading $Tool v$Version (windows/$Arch)..." -ForegroundColor Cyan
            Invoke-WebRequest -Uri "$BaseUrl/$Archive" -OutFile $ArchivePath
            Invoke-WebRequest -Uri "$BaseUrl/checksums.txt" -OutFile $ChecksumsPath

            $Expected = (Get-Content $ChecksumsPath | Where-Object { $_ -match "\s+\*?$([regex]::Escape($Archive))$" } | Select-Object -First 1)
            if (-not $Expected) { throw "Checksum entry for $Archive not found" }
            $ExpectedHash = ($Expected -split "\s+")[0].ToLowerInvariant()
            $ActualHash = (Get-FileHash -Algorithm SHA256 -Path $ArchivePath).Hash.ToLowerInvariant()
            if ($ActualHash -ne $ExpectedHash) { throw "SHA-256 checksum mismatch for $Archive" }
            Write-Host "Verified SHA-256 checksum" -ForegroundColor Green

            Expand-Archive -Path $ArchivePath -DestinationPath $TmpDir -Force
            New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
            Copy-Item -Path (Join-Path $TmpDir "$Tool.exe") -Destination (Join-Path $InstallDir "$Tool.exe") -Force
            $Installed = $true
        } catch {
            if ($Fix) {
                Write-Host "Prebuilt binary failed ($_); falling back to native Go build..." -ForegroundColor Yellow
            } else {
                throw
            }
        }
    }

    if (-not $Installed) {
        Install-FromSource
    }

    $Exe = Join-Path $InstallDir "$Tool.exe"
    $VerOut = & $Exe --version 2>&1
    if ($LASTEXITCODE -ne 0) {
        if ($Fix) {
            Write-Host "Smoke test failed; rebuilding from source..." -ForegroundColor Yellow
            Install-FromSource
            $VerOut = & $Exe --version 2>&1
        } else {
            throw "$Exe failed smoke test (rerun with -Fix)"
        }
    }

    if (-not $NoModifyPath) {
        $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
        $Entries = @()
        if ($UserPath) { $Entries = $UserPath -split ";" | Where-Object { $_ -ne "" } }
        if ($Entries -notcontains $InstallDir) {
            $NewPath = (@($InstallDir) + $Entries) -join ";"
            [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
            $env:Path = "$InstallDir;$env:Path"
            Write-Host "Added $InstallDir to User PATH (restart terminal to pick up changes)." -ForegroundColor Yellow
        }
    }

    if (-not $NoShellHook -and $PROFILE) {
        $ProfileDir = Split-Path -Parent $PROFILE
        if ($ProfileDir -and -not (Test-Path $ProfileDir)) {
            New-Item -ItemType Directory -Force -Path $ProfileDir | Out-Null
        }
        $HasHook = (Test-Path $PROFILE) -and ((Get-Content $PROFILE -Raw -ErrorAction SilentlyContinue) -match "NV_DEST_FILE|nv --init")
        if (-not $HasHook) {
            $Snippet = & $Exe --init pwsh | Out-String
            Add-Content -Path $PROFILE -Value "`n# nv (cd-on-exit shell integration)`n$Snippet"
            Write-Host "Added cd-on-exit nv() wrapper to $PROFILE" -ForegroundColor Green
        }
    }

    Write-Host "Verified: $VerOut ($Exe)" -ForegroundColor Green
    Write-Host "`nDone! Run: $Tool" -ForegroundColor Green
} finally {
    Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}
