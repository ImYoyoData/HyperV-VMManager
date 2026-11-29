# 构建 HyperV 内网穿透服务端（Windows PowerShell）
# 用法: $env:VERSION="0.1.0"; .\tunnelserver\build.ps1
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    $version = if ($env:VERSION) { $env:VERSION } else { "0.6.0" }
    $out = Join-Path $root "dist\tunnelserver"
    New-Item -ItemType Directory -Force -Path $out | Out-Null

    $targets = @(
        @{ OS = "linux";   Arch = "amd64"; Name = "hv-tunnelserver-linux-amd64" },
        @{ OS = "linux";   Arch = "arm64"; Name = "hv-tunnelserver-linux-arm64" },
        @{ OS = "windows"; Arch = "amd64"; Name = "hv-tunnelserver-windows-amd64.exe" },
        @{ OS = "windows"; Arch = "arm64"; Name = "hv-tunnelserver-windows-arm64.exe" }
    )

    foreach ($target in $targets) {
        Write-Host "building $($target.Name)"
        $env:GOOS = $target.OS
        $env:GOARCH = $target.Arch
        $env:CGO_ENABLED = "0"
        go build -trimpath -ldflags "-s -w -X main.version=$version" `
            -o (Join-Path $out $target.Name) ./tunnelserver
        if ($LASTEXITCODE -ne 0) { throw "构建失败: $($target.Name)" }
    }

    Copy-Item (Join-Path $root "tunnelserver\README.md") (Join-Path $out "README.md") -Force
    Write-Host "输出目录: $out"
} finally {
    Pop-Location
}
