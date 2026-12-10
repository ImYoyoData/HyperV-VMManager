#requires -Version 5.1
<#
.SYNOPSIS
    编译 Hyper-V 网页控制台套壳（Windows）。

.DESCRIPTION
    套壳用 Wails v3（WebView2）实现，体积约 12 MB，不再使用 Electron。
    如果本机安装了 wails3，会生成带自定义图标和版本信息的 .syso 资源；
    没有安装也可以编译，只是 exe 使用默认图标。

.EXAMPLE
    .\shell\build.ps1 -Version 0.16.12

.EXAMPLE
    .\shell\build.ps1 -Version 0.16.12 -Arch arm64 -Output dist
#>
[CmdletBinding()]
param(
    # 套壳版本号，会写入 exe 属性并在文件名中体现。
    [string]$Version = "0.0.0",

    # 目标架构：amd64 / arm64。
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",

    # 输出目录，默认是 shell\dist。
    [string]$Output = ""
)

$ErrorActionPreference = "Stop"

$ShellDir = if ($PSScriptRoot) { $PSScriptRoot } else { (Get-Location).Path }
$ProjectRoot = Split-Path $ShellDir -Parent
$Version = $Version.Trim().TrimStart("v", "V")
if ([string]::IsNullOrWhiteSpace($Version)) {
    $Version = "0.0.0"
}

if ([string]::IsNullOrWhiteSpace($Output)) {
    $Output = Join-Path $ShellDir "dist"
}
$Output = [System.IO.Path]::GetFullPath($Output)
if (-not (Test-Path $Output)) {
    New-Item -ItemType Directory -Path $Output -Force | Out-Null
}

$goCmd = Get-Command go -ErrorAction SilentlyContinue
if (-not $goCmd) {
    throw "找不到 go 命令，请先安装 Go 并加入 PATH。"
}
$wailsCmd = Get-Command wails3 -ErrorAction SilentlyContinue

$sysoPath = Join-Path $ShellDir "shell_windows_$Arch.syso"
$infoPath = Join-Path $Output ".shell-info.json"
try {
    if ($wailsCmd) {
        Write-Host "    生成 Windows 图标与版本资源" -ForegroundColor DarkGray
        $info = @{
            fixed = @{
                file_version    = $Version
                product_version = $Version
            }
            info  = @{
                "0409" = @{
                    FileVersion     = $Version
                    ProductVersion  = $Version
                    CompanyName     = "YoyoData"
                    FileDescription = "Hyper-V 网页控制台套壳"
                    LegalCopyright  = "(c) 2026, Yoyo"
                    ProductName     = "Hyper-V Console Shell"
                    Comments        = "Hyper-V Console Shell"
                }
            }
        }
        [System.IO.File]::WriteAllText($infoPath, ($info | ConvertTo-Json -Depth 8), (New-Object System.Text.UTF8Encoding($false)))

        Push-Location $ShellDir
        try {
            & $wailsCmd.Source generate syso `
                -arch $Arch `
                -icon (Join-Path $ShellDir "build\icon.ico") `
                -manifest (Join-Path $ShellDir "build\windows\wails.exe.manifest") `
                -info $infoPath `
                -out $sysoPath
            if ($LASTEXITCODE -ne 0) {
                throw "生成 syso 失败（退出码 $LASTEXITCODE）"
            }
        }
        finally {
            Pop-Location
        }
    }
    else {
        Write-Host "    未安装 wails3，跳过图标/版本资源" -ForegroundColor Yellow
    }

    $archLabel = if ($Arch -eq "amd64") { "x64" } else { $Arch }
    $exePath = Join-Path $Output "HyperV-Console-Shell-$Version-Windows-$archLabel.exe"
    $ldflags = "-w -s -H windowsgui -X main.version=$Version"

    Write-Host "    编译 Windows 套壳 ($Arch)" -ForegroundColor DarkGray
    $oldGOOS = $env:GOOS
    $oldGOARCH = $env:GOARCH
    $oldCGO = $env:CGO_ENABLED
    try {
        $env:GOOS = "windows"
        $env:GOARCH = $Arch
        $env:CGO_ENABLED = "0"
        Push-Location $ShellDir
        try {
            & $goCmd.Source build -tags production -trimpath -buildvcs=false -ldflags $ldflags -o $exePath .
            if ($LASTEXITCODE -ne 0) {
                throw "编译套壳失败（退出码 $LASTEXITCODE）"
            }
        }
        finally {
            Pop-Location
        }
    }
    finally {
        $env:GOOS = $oldGOOS
        $env:GOARCH = $oldGOARCH
        $env:CGO_ENABLED = $oldCGO
    }

    Get-Item $exePath | Select-Object Name, @{ Name = "Size"; Expression = { "{0:N1} MB" -f ($_.Length / 1MB) } } | Format-Table -AutoSize
}
finally {
    if (Test-Path $sysoPath) {
        Remove-Item -LiteralPath $sysoPath -Force -ErrorAction SilentlyContinue
    }
    if (Test-Path $infoPath) {
        Remove-Item -LiteralPath $infoPath -Force -ErrorAction SilentlyContinue
    }
}
