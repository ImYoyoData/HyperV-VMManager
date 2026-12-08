#requires -Version 5.1
<#
.SYNOPSIS
    编译 Hyper-V 虚拟机管理助手，并按当前版本号输出到独立目录。

.DESCRIPTION
    默认读取 build/config.yml 里的版本号，创建 .\dist\<版本>\ 目录。
    不带参数运行时会弹出菜单，让你选择只编译桌面版、只编译服务器版，
    或者全部编译；也可以在命令行用参数直接指定。
    会自动完成：Wails 绑定、前端构建、Windows 图标/版本资源、Go 编译。

.EXAMPLE
    .\build.ps1
    弹出菜单选择要编译的内容

.EXAMPLE
    .\build.ps1 -All
    不弹菜单，直接编译桌面版 + 服务器版

.EXAMPLE
    .\build.ps1 -DesktopOnly
    只编译桌面版

.EXAMPLE
    .\build.ps1 -ServerOnly
    只编译服务器版

.EXAMPLE
    .\build.ps1 -All -Clean
    清空版本目录并全部重新编译

.EXAMPLE
    .\build.ps1 -Version 0.13.0
    指定版本号，输出到 dist\0.13.0\

.EXAMPLE
    .\build.ps1 -DebugBuild
    生成带控制台窗口的调试版本（方便看日志）
#>
[CmdletBinding()]
param(
    # 不填则自动读取 build/config.yml 里的 version。
    [string]$Version = "",

    # 目标架构：amd64 / arm64。
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",

    # 版本目录放在哪里。默认是项目下的 dist 目录，即 .\dist\0.12.1\。
    [string]$OutputRoot = "dist",

    # 只编译桌面版（带窗口）。
    [switch]$DesktopOnly,

    # 桌面版 + 服务器版都编译。
    [switch]$Server,

    # 只编译服务器版（无窗口，后台运行）。
    [switch]$ServerOnly,

    # 编译全部（桌面版 + 服务器版），不弹菜单。
    [switch]$All,

    # 不弹选择菜单。未指定目标时默认编译全部。
    [switch]$NoMenu,

    # 构建前清空该版本目录。
    [switch]$Clean,

    # 跳过前端构建（要求 frontend/dist 已经存在）。
    [switch]$SkipFrontend,

    # 跳过 Wails 绑定生成。
    [switch]$SkipBindings,

    # 跳过 Windows 控制台套壳编译。
    [switch]$SkipShell,

    # 调试构建：保留控制台窗口和调试符号。
    [switch]$DebugBuild
)

$ErrorActionPreference = "Stop"

# ---------- 基础路径与工具 ----------
$ProjectRoot = if ($PSScriptRoot) { $PSScriptRoot } else { (Get-Location).Path }
$FrontendDir = Join-Path $ProjectRoot "frontend"
$BuildDir = Join-Path $ProjectRoot "build"
$AppName = "hyperv-vmmanager"

function Write-Step {
    param([string]$Message)
    Write-Host ""
    Write-Host "==> $Message" -ForegroundColor Cyan
}

function Write-Ok {
    param([string]$Message)
    Write-Host "    $Message" -ForegroundColor Green
}

function Write-Warn {
    param([string]$Message)
    Write-Host "    $Message" -ForegroundColor Yellow
}

function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [string[]]$Arguments = @(),
        [string]$WorkingDirectory = $ProjectRoot
    )

    Write-Host "    > $FilePath $($Arguments -join ' ')" -ForegroundColor DarkGray
    Push-Location $WorkingDirectory
    try {
        & $FilePath @Arguments
        if ($LASTEXITCODE -ne 0) {
            throw "命令执行失败（退出码 $LASTEXITCODE）：$FilePath $($Arguments -join ' ')"
        }
    }
    finally {
        Pop-Location
    }
}

function Get-ProjectVersion {
    param([string]$Root)

    $configPath = Join-Path $Root "build\config.yml"
    if (Test-Path $configPath) {
        $match = Select-String -Path $configPath -Pattern '^\s*version:\s*"([^"]+)"' -List | Select-Object -First 1
        if ($match -and $match.Matches.Count -gt 0) {
            return $match.Matches[0].Groups[1].Value.Trim()
        }
    }

    $servicePath = Join-Path $Root "internal\service\service.go"
    if (Test-Path $servicePath) {
        $match = Select-String -Path $servicePath -Pattern 'appVersion\s*=\s*"([^"]+)"' -List | Select-Object -First 1
        if ($match -and $match.Matches.Count -gt 0) {
            return $match.Matches[0].Groups[1].Value.Trim()
        }
    }

    throw "无法读取版本号：请检查 build/config.yml 或 internal/service/service.go，或用 -Version 指定。"
}

function Read-BuildTarget {
    while ($true) {
        Write-Host ""
        Write-Host "请选择要编译的内容：" -ForegroundColor White
        Write-Host "  1. 只编译桌面版（带窗口，日常使用）"
        Write-Host "  2. 只编译服务器版（无窗口，后台/开机启动使用）"
        Write-Host "  3. 全部编译（桌面版 + 服务器版）"
        Write-Host "  4. 退出"
        $choice = Read-Host "请输入序号 [3]"
        if ([string]::IsNullOrWhiteSpace($choice)) {
            $choice = "3"
        }
        switch ($choice.Trim()) {
            "1" { return @($true, $false) }
            "2" { return @($false, $true) }
            "3" { return @($true, $true) }
            "4" { return @($false, $false) }
            default {
                Write-Warn "请输入 1、2、3 或 4。"
            }
        }
    }
}

if (-not (Test-Path (Join-Path $ProjectRoot "go.mod"))) {
    throw "当前目录不是项目根目录：找不到 go.mod（$ProjectRoot）"
}

if (-not $Version -or $Version.Trim() -eq "") {
    $Version = Get-ProjectVersion -Root $ProjectRoot
}
$Version = $Version.Trim().TrimStart("v", "V")
if ($Version -notmatch '^[0-9A-Za-z][0-9A-Za-z._-]*$') {
    throw "版本号格式不正确：$Version"
}
$VersionLabel = $Version

$goCmd = Get-Command go -ErrorAction SilentlyContinue
if (-not $goCmd) {
    throw "找不到 go 命令，请先安装 Go 并加入 PATH。"
}
$npmCmd = Get-Command npm.cmd -ErrorAction SilentlyContinue
if (-not $npmCmd) {
    $npmCmd = Get-Command npm -ErrorAction SilentlyContinue
}
if (-not $SkipFrontend -and -not $npmCmd) {
    throw "找不到 npm 命令，请先安装 Node.js，或使用 -SkipFrontend。"
}
$wailsCmd = Get-Command wails3 -ErrorAction SilentlyContinue

# ---------- 选择编译目标 ----------
if ($DesktopOnly -and $ServerOnly) {
    throw "-DesktopOnly 和 -ServerOnly 不能同时使用。"
}
if (($Server -or $All) -and ($DesktopOnly -or $ServerOnly)) {
    throw "-Server/-All 不能和 -DesktopOnly/-ServerOnly 同时使用。"
}

$buildDesktop = $false
$buildServer = $false

if ($DesktopOnly) {
    $buildDesktop = $true
}
elseif ($ServerOnly) {
    $buildServer = $true
}
elseif ($Server -or $All) {
    $buildDesktop = $true
    $buildServer = $true
}
elseif ($NoMenu) {
    # 自动化场景：不弹菜单时默认全部编译。
    $buildDesktop = $true
    $buildServer = $true
}
elseif ([Console]::IsInputRedirected) {
    Write-Warn "当前不是交互式终端，默认编译全部（桌面版 + 服务器版）。"
    $buildDesktop = $true
    $buildServer = $true
}
else {
    $selection = Read-BuildTarget
    $buildDesktop = [bool]$selection[0]
    $buildServer = [bool]$selection[1]
}

if (-not $buildDesktop -and -not $buildServer) {
    Write-Host ""
    Write-Host "已取消，没有编译任何内容。" -ForegroundColor Yellow
    exit 0
}

$targetLabel = if ($buildDesktop -and $buildServer) {
    "桌面版 + 服务器版"
}
elseif ($buildDesktop) {
    "只编译桌面版"
}
else {
    "只编译服务器版"
}

# ---------- 输出目录 ----------
$OutputRootPath = if ([System.IO.Path]::IsPathRooted($OutputRoot)) {
    [System.IO.Path]::GetFullPath($OutputRoot)
}
else {
    [System.IO.Path]::GetFullPath((Join-Path $ProjectRoot $OutputRoot))
}
$VersionDir = Join-Path $OutputRootPath $VersionLabel

Write-Host ""
Write-Host "Hyper-V 虚拟机管理助手 构建" -ForegroundColor White
Write-Host "  版本      : $Version"
Write-Host "  目标架构  : windows/$Arch"
Write-Host "  编译目标  : $targetLabel"
Write-Host "  输出目录  : $VersionDir"
Write-Host "  Wails CLI : $(if ($wailsCmd) { $wailsCmd.Source } else { '未安装（跳过图标/版本资源与绑定生成）' })"

if ($Clean -and (Test-Path $VersionDir)) {
    Write-Step "清理旧版本目录"
    Remove-Item -LiteralPath $VersionDir -Recurse -Force
    Write-Ok "已删除 $VersionDir"
}
if (-not (Test-Path $VersionDir)) {
    New-Item -ItemType Directory -Path $VersionDir -Force | Out-Null
}

$sysoPath = Join-Path $ProjectRoot "wails_windows_$Arch.syso"

try {
    # ---------- 1. Wails 绑定 ----------
    if ($SkipBindings) {
        Write-Step "跳过 Wails 绑定生成（-SkipBindings）"
    }
    elseif ($wailsCmd) {
        Write-Step "生成 Wails 前端绑定"
        Invoke-Native -FilePath $wailsCmd.Source `
            -Arguments @("generate", "bindings", "-clean=true", "-ts", "-i") `
            -WorkingDirectory $ProjectRoot
        Write-Ok "绑定已生成到 frontend/bindings"
    }
    else {
        Write-Step "跳过 Wails 绑定生成"
        Write-Warn "未安装 wails3。安装方法：go install github.com/wailsapp/wails/v3/cmd/wails3@latest"
    }

    # ---------- 2. 前端构建 ----------
    if ($SkipFrontend) {
        Write-Step "跳过前端构建（-SkipFrontend）"
        if (-not (Test-Path (Join-Path $FrontendDir "dist\index.html"))) {
            throw "frontend/dist 不存在，无法跳过前端构建。"
        }
    }
    else {
        Write-Step "构建前端"
        if (-not (Test-Path (Join-Path $FrontendDir "node_modules"))) {
            Write-Step "安装前端依赖（首次构建可能需要几分钟）"
            Invoke-Native -FilePath $npmCmd.Source -Arguments @("install") -WorkingDirectory $FrontendDir
        }
        Invoke-Native -FilePath $npmCmd.Source -Arguments @("run", "build") -WorkingDirectory $FrontendDir
        if (-not (Test-Path (Join-Path $FrontendDir "dist\index.html"))) {
            throw "前端构建完成，但没有找到 frontend/dist/index.html。"
        }
        Write-Ok "前端资源已生成到 frontend/dist"
    }

    # ---------- 3. Windows 图标 / 版本资源 ----------
    if ($wailsCmd) {
        Write-Step "生成 Windows 图标与版本资源"
        $iconPath = Join-Path $BuildDir "windows\icon.ico"
        if (-not (Test-Path $iconPath)) {
            Write-Warn "缺少 build/windows/icon.ico，尝试从 appicon.png 生成"
            Invoke-Native -FilePath $wailsCmd.Source `
                -Arguments @("generate", "icons", "-input", "appicon.png", "-windowsfilename", "windows/icon.ico") `
                -WorkingDirectory $BuildDir
        }
        if (Test-Path $sysoPath) {
            Remove-Item -LiteralPath $sysoPath -Force
        }
        Invoke-Native -FilePath $wailsCmd.Source `
            -Arguments @(
                "generate", "syso",
                "-arch", $Arch,
                "-icon", "windows/icon.ico",
                "-manifest", "windows/wails.exe.manifest",
                "-info", "windows/info.json",
                "-out", "..\wails_windows_$Arch.syso"
            ) `
            -WorkingDirectory $BuildDir
        if (-not (Test-Path $sysoPath)) {
            throw "未能生成 Windows 资源文件：$sysoPath"
        }
        Write-Ok "已生成 $(Split-Path $sysoPath -Leaf)"
    }
    else {
        Write-Step "跳过 Windows 图标与版本资源"
        Write-Warn "未安装 wails3，编译出的 exe 不会有自定义图标和版本信息。"
    }

    # ---------- 4. Go 编译 ----------
    Write-Step "编译 Go 程序"
    $oldGOOS = $env:GOOS
    $oldGOARCH = $env:GOARCH
    $oldCGO = $env:CGO_ENABLED
    try {
        $env:GOOS = "windows"
        $env:GOARCH = $Arch
        $env:CGO_ENABLED = "0"

        if ($buildDesktop) {
            $desktopExe = Join-Path $VersionDir "$AppName.exe"
            $desktopLdFlags = if ($DebugBuild) { "" } else { "-w -s -H windowsgui" }
            $desktopArgs = @("build", "-trimpath", "-buildvcs=false", "-tags", "production")
            if ($desktopLdFlags -ne "") {
                $desktopArgs += "-ldflags=$desktopLdFlags"
            }
            $desktopArgs += @("-o", $desktopExe, ".")
            Invoke-Native -FilePath $goCmd.Source -Arguments $desktopArgs -WorkingDirectory $ProjectRoot
            Write-Ok "桌面版：$desktopExe"
        }

        if ($buildServer) {
            Write-Step "编译服务器版"
            $serverExe = Join-Path $VersionDir "$AppName-server.exe"
            $serverLdFlags = if ($DebugBuild) { "" } else { "-w -s" }
            $serverArgs = @("build", "-trimpath", "-buildvcs=false", "-tags", "server")
            if ($serverLdFlags -ne "") {
                $serverArgs += "-ldflags=$serverLdFlags"
            }
            $serverArgs += @("-o", $serverExe, ".")
            Invoke-Native -FilePath $goCmd.Source -Arguments $serverArgs -WorkingDirectory $ProjectRoot
            Write-Ok "服务器版：$serverExe"
        }
    }
    finally {
        $env:GOOS = $oldGOOS
        $env:GOARCH = $oldGOARCH
        $env:CGO_ENABLED = $oldCGO
    }

    # ---------- 4.5 Windows 控制台套壳 ----------
    # 套壳用 Wails v3（WebView2）实现，只编译 Windows；macOS 版本由 CI 在
    # macOS runner 上编译（需要 cgo 和 Xcode 工具链）。
    $shellLabel = "未构建"
    if ($SkipShell) {
        Write-Step "跳过 Windows 控制台套壳（-SkipShell）"
        $shellLabel = "跳过（-SkipShell）"
    }
    elseif (-not $buildDesktop) {
        Write-Step "跳过 Windows 控制台套壳（本次未编译桌面版）"
        $shellLabel = "未构建（本次未编译桌面版）"
    }
    else {
        Write-Step "编译 Windows 控制台套壳"
        $shellScript = Join-Path $ProjectRoot "shell\build.ps1"
        if (-not (Test-Path $shellScript)) {
            Write-Warn "缺少 shell/build.ps1，跳过控制台套壳。"
            $shellLabel = "跳过（缺少套壳工程）"
        }
        else {
            & $shellScript -Version $Version -Arch $Arch -Output $VersionDir
            $archLabel = if ($Arch -eq "amd64") { "x64" } else { $Arch }
            $shellTarget = Join-Path $VersionDir "HyperV-Console-Shell-$Version-Windows-$archLabel.exe"
            if (-not (Test-Path $shellTarget)) {
                throw "套壳构建完成，但没有找到 $shellTarget。"
            }
            $shellLabel = Split-Path $shellTarget -Leaf
            Write-Ok "控制台套壳：$shellTarget"
        }
    }

    # ---------- 5. 说明文件与校验和 ----------
    Write-Step "写入构建信息"
    $commit = "unknown"
    $gitCmd = Get-Command git -ErrorAction SilentlyContinue
    if ($gitCmd) {
        Push-Location $ProjectRoot
        try {
            $commitOutput = & $gitCmd.Source rev-parse --short HEAD 2>$null
            if ($LASTEXITCODE -eq 0 -and $commitOutput) {
                $commit = "$commitOutput".Trim()
            }
        }
        catch {
            $commit = "unknown"
        }
        finally {
            Pop-Location
        }
    }

    $goVersion = (& $goCmd.Source version) -join " "
    $buildTime = (Get-Date).ToString("yyyy-MM-dd HH:mm:ss zzz")
    $desktopLabel = if ($buildDesktop) { "$AppName.exe" } else { "未构建（本次未选择）" }
    $serverLabel = if ($buildServer) { "$AppName-server.exe" } else { "未构建（本次未选择）" }
    $buildInfo = @"
Hyper-V 虚拟机管理助手
========================
版本        : $Version
构建时间    : $buildTime
目标平台    : windows/$Arch
Git 提交    : $commit
Go 版本     : $goVersion
桌面程序    : $desktopLabel
服务器程序  : $serverLabel
控制台套壳  : $shellLabel
构建目录    : $VersionDir
"@
    $buildInfoPath = Join-Path $VersionDir "BUILD-INFO.txt"
    [System.IO.File]::WriteAllText($buildInfoPath, $buildInfo, (New-Object System.Text.UTF8Encoding($false)))

    $exeFiles = @(Get-ChildItem -Path $VersionDir -Filter "*.exe" -File)
    if ($exeFiles.Count -gt 0) {
        $checksumLines = foreach ($file in $exeFiles) {
            $hash = (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
            "$hash  $($file.Name)"
        }
        $checksumPath = Join-Path $VersionDir "checksums.txt"
        [System.IO.File]::WriteAllText($checksumPath, (($checksumLines -join "`r`n") + "`r`n"), (New-Object System.Text.UTF8Encoding($false)))
        Write-Ok "已生成 checksums.txt"
    }

    foreach ($docName in @("README.md", "CHANGELOG.md", "LICENSE")) {
        $docPath = Join-Path $ProjectRoot $docName
        if (Test-Path $docPath) {
            Copy-Item -LiteralPath $docPath -Destination (Join-Path $VersionDir $docName) -Force
        }
    }

    Write-Host ""
    Write-Host "构建完成" -ForegroundColor Green
    Write-Host "  输出目录：$VersionDir" -ForegroundColor Green
    Get-ChildItem -LiteralPath $VersionDir -File |
        Select-Object Name, @{ Name = "Size"; Expression = { "{0:N1} MB" -f ($_.Length / 1MB) } } |
        Format-Table -AutoSize
}
finally {
    if (Test-Path $sysoPath) {
        Remove-Item -LiteralPath $sysoPath -Force -ErrorAction SilentlyContinue
    }
}
