package hyperv

import (
	"strings"
	"testing"
)

func baseRawEnvironment() rawEnvironment {
	return rawEnvironment{
		ComputerName:                  "TEST-PC",
		ProductName:                   "Windows 11 Pro",
		EditionID:                     "Professional",
		DisplayVersion:                "24H2",
		BuildNumber:                   "26100.2314",
		InstallationType:              "Client",
		CPUName:                       "Test CPU",
		CPUCores:                      8,
		LogicalProcessors:             16,
		TotalMemoryMB:                 32768,
		IsAdmin:                       true,
		HypervisorPresent:             true,
		VirtualizationFirmwareEnabled: true,
		SLATSupported:                 true,
		HyperVFeatureState:            "Enabled",
		HyperVFeatureKnown:            true,
		HyperVFunctional:              true,
		HyperVModuleAvailable:         true,
		HyperVVersion:                 "2.0.0.0",
		VMServiceStatus:               "Running",
		TermServiceStatus:             "Running",
		TermServicePresent:            true,
		EnhancedSessionEnabled:        true,
		EnhancedSessionKnown:          true,
		SystemDriveFreeGB:             200,
		SystemDriveTotalGB:            500,
		BestDataDrive:                 "D:",
		BestDataDriveFreeGB:           800,
		FirmwareMode:                  "UEFI",
		SecureBootCapable:             true,
	}
}

func TestEvaluateEnvironmentReady(t *testing.T) {
	status := evaluateEnvironment(baseRawEnvironment())
	if !status.Ready {
		t.Fatalf("完整环境应当 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
	if status.Overall != "ready" {
		t.Fatalf("整体状态应为 ready，实际 %s", status.Overall)
	}
	if !strings.Contains(status.AIHelperPrompt, "TEST-PC") {
		t.Fatal("AI 提示词缺少设备信息")
	}
}

func TestEvaluateEnvironmentServerFeatureUnknownButFunctional(t *testing.T) {
	// Windows Server 2019 上 Hyper-V 是服务器角色，Get-WindowsOptionalFeature
	// 可能读不到状态；只要 Get-VMHost 成功，就应判定组件可用。
	raw := baseRawEnvironment()
	raw.ProductName = "Windows Server 2019 Standard"
	raw.EditionID = "ServerStandard"
	raw.InstallationType = "Server"
	raw.HyperVFeatureState = "Unknown"
	raw.HyperVFeatureKnown = false
	raw.HyperVFunctional = true

	status := evaluateEnvironment(raw)
	if !status.Ready {
		t.Fatalf("服务器角色且 Get-VMHost 成功时应 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
	if status.Overall != "ready" {
		t.Fatalf("整体状态应为 ready，实际 %s", status.Overall)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "hyperv-feature" && check.Status == CheckOK {
			found = true
		}
	}
	if !found {
		t.Fatal("Hyper-V 组件检查应通过")
	}
}

func TestEvaluateEnvironmentSlatUnknownButHypervisorRunning(t *testing.T) { // 用户机器上 Hyper-V 已运行，但 WMI 可能报告 SLAT=false。
	// 这种情况不能判定为不支持。
	raw := baseRawEnvironment()
	raw.SLATSupported = false
	raw.HypervisorPresent = true
	raw.VirtualizationFirmwareEnabled = false

	status := evaluateEnvironment(raw)
	if !status.Ready {
		t.Fatalf("Hypervisor 已运行但 SLAT WMI 为 false 时应 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
	if status.Overall != "ready" {
		t.Fatalf("整体状态应为 ready，实际 %s", status.Overall)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "virtualization" && check.Status == CheckOK {
			found = true
		}
	}
	if !found {
		t.Fatal("CPU 虚拟化检查应通过")
	}
}

func TestEvaluateEnvironmentSlatUnknownButFirmwareEnabled(t *testing.T) {
	raw := baseRawEnvironment()
	raw.SLATSupported = false
	raw.HypervisorPresent = false
	raw.VirtualizationFirmwareEnabled = true

	status := evaluateEnvironment(raw)
	if !status.Ready {
		t.Fatalf("固件虚拟化已开启时应 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
}

func TestEvaluateEnvironmentHomeEdition(t *testing.T) {
	raw := baseRawEnvironment()
	raw.EditionID = "Core"
	raw.ProductName = "Windows 11 家庭版"
	raw.HyperVFeatureState = "Unknown"
	raw.HyperVFeatureKnown = false
	status := evaluateEnvironment(raw)
	if status.Overall != "unsupported" {
		t.Fatalf("家庭版应为 unsupported，实际 %s", status.Overall)
	}
	if status.SupportedEdition {
		t.Fatal("家庭版不应被判断为支持")
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "edition" && check.Action == "upgrade-windows" {
			found = true
		}
	}
	if !found {
		t.Fatal("家庭版检查项应提供升级建议")
	}
}

func TestEvaluateEnvironmentNoVirtualization(t *testing.T) {
	raw := baseRawEnvironment()
	raw.HypervisorPresent = false
	raw.VirtualizationFirmwareEnabled = false
	status := evaluateEnvironment(raw)
	if status.Ready {
		t.Fatal("未开启虚拟化时不应 ready")
	}
	if status.Overall != "needs-action" {
		t.Fatalf("应为 needs-action，实际 %s", status.Overall)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "virtualization" && check.Action == "bios" {
			found = true
		}
	}
	if !found {
		t.Fatal("应提示 BIOS/UEFI 开启虚拟化")
	}
}

func TestEvaluateEnvironmentHyperVDisabled(t *testing.T) {
	raw := baseRawEnvironment()
	raw.HyperVFeatureState = "Disabled"
	raw.HyperVFunctional = false
	raw.HyperVModuleAvailable = false
	raw.VMServiceStatus = "Absent"
	status := evaluateEnvironment(raw)
	if status.Ready {
		t.Fatal("Hyper-V 功能未启用时不应 ready")
	}
	found := false
	for _, check := range status.Checks {
		// 已安装但未启用时优先给"一键启用"，用户不用自己去翻 Windows 功能面板。
		if check.ID == "hyperv-feature" && check.Action == "install-hyperv" {
			found = true
		}
	}
	if !found {
		t.Fatal("应提供一键启用 Hyper-V 的操作")
	}
}

// 后端产出的 action 必须都是前端认识的值，否则按钮点了会静默无反应。
func TestEnvironmentCheckActionsAreKnown(t *testing.T) {
	known := map[string]bool{
		"none": true, "elevate": true, "install-hyperv": true,
		"open-features": true, "open-services": true,
		"bios": true, "upgrade-windows": true, "gpu-help": true,
		"fix-enhanced-session": true,
	}
	// 覆盖多个分支组合，尽量让所有 action 都出现一次。
	cases := []rawEnvironment{
		baseRawEnvironment(),
		func() rawEnvironment { r := baseRawEnvironment(); r.IsAdmin = false; return r }(),
		func() rawEnvironment { r := baseRawEnvironment(); r.EditionID = "Core"; return r }(),
		func() rawEnvironment {
			r := baseRawEnvironment()
			r.HyperVFeatureState = "Disabled"
			r.HyperVFunctional = false
			return r
		}(),
		func() rawEnvironment {
			r := baseRawEnvironment()
			r.HyperVFunctional = false
			r.VMServiceStatus = "Absent"
			return r
		}(),
		func() rawEnvironment {
			r := baseRawEnvironment()
			r.HypervisorPresent = false
			r.VirtualizationFirmwareEnabled = false
			return r
		}(),
		func() rawEnvironment { r := baseRawEnvironment(); r.FirmwareMode = "Legacy"; return r }(),
		func() rawEnvironment { r := baseRawEnvironment(); r.EnhancedSessionEnabled = false; return r }(),
	}
	for i, raw := range cases {
		for _, check := range evaluateEnvironment(raw).Checks {
			if !known[check.Action] {
				t.Fatalf("第 %d 组用例的 %s 使用了前端不认识的 action: %q", i, check.ID, check.Action)
			}
		}
	}
}

func TestEvaluateEnvironmentEnhancedSessionWarningOnly(t *testing.T) {
	raw := baseRawEnvironment()
	raw.EnhancedSessionEnabled = false
	status := evaluateEnvironment(raw)
	if !status.Ready {
		t.Fatalf("增强会话关闭不应阻止应用 ready，实际 %s", status.Overall)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "enhanced-session" && check.Action == "fix-enhanced-session" {
			found = true
		}
	}
	if !found {
		t.Fatal("应提供修复增强会话的入口")
	}
}

func TestEvaluateEnvironmentClientGPUParavirtualOnly(t *testing.T) {
	raw := baseRawEnvironment()
	raw.GPUs = []GPUDevice{{Name: "Test GPU"}}
	raw.PartitionableGPUs = []PartitionableGPU{{
		Name:                 `\\?\PCI#VEN_10DE#GPUPARAV`,
		Paravirtual:          true,
		ValidPartitionCounts: []int32{32},
		PartitionCount:       32,
		TotalVRAMBytes:       8 << 30,
	}}

	status := evaluateEnvironment(raw)
	if status.GPUAssignmentSupported {
		t.Fatal("客户端 GPU-PV 不应被判断为官方 GPU-P")
	}
	if status.GPUAssignmentMode != "gpupv" {
		t.Fatalf("GPU 分配模式应为 gpupv，实际 %s", status.GPUAssignmentMode)
	}
	if !status.Ready {
		t.Fatalf("GPU 警告不应阻止 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "gpu" && check.Status == CheckWarn && check.Action == "gpu-help" {
			found = true
		}
	}
	if !found {
		t.Fatal("客户端应显示 GPU 显存分配警告和说明入口")
	}
}

func TestEvaluateEnvironmentServer2025GPUP(t *testing.T) {
	raw := baseRawEnvironment()
	raw.ProductName = "Windows Server 2025 Standard"
	raw.EditionID = "ServerStandard"
	raw.InstallationType = "Server"
	raw.BuildNumber = "26100.1000"
	raw.GPUs = []GPUDevice{{Name: "NVIDIA A2"}}
	raw.PartitionableGPUs = []PartitionableGPU{{
		Name:                 `\\?\PCI#VEN_10DE&DEV_25B6`,
		ValidPartitionCounts: []int32{2, 4, 8, 16},
		PartitionCount:       4,
		TotalVRAMBytes:       16 << 30,
		AvailableVRAMBytes:   16 << 30,
	}}

	status := evaluateEnvironment(raw)
	if !status.GPUAssignmentSupported {
		t.Fatal("Windows Server 2025 + 可分区 GPU 应支持官方 GPU-P")
	}
	if status.GPUAssignmentMode != "gpup" {
		t.Fatalf("GPU 分配模式应为 gpup，实际 %s", status.GPUAssignmentMode)
	}
	found := false
	for _, check := range status.Checks {
		if check.ID == "gpu" && check.Status == CheckOK {
			found = true
		}
	}
	if !found {
		t.Fatal("Server 2025 可分区 GPU 检查应通过")
	}
}

func TestEvaluateEnvironmentServer2025WithoutPartitionableGPU(t *testing.T) {
	raw := baseRawEnvironment()
	raw.ProductName = "Windows Server 2025 Standard"
	raw.EditionID = "ServerStandard"
	raw.InstallationType = "Server"
	raw.BuildNumber = "26100.1000"
	raw.GPUs = []GPUDevice{{Name: "Consumer GPU"}}

	status := evaluateEnvironment(raw)
	if status.GPUAssignmentSupported {
		t.Fatal("没有可分区 GPU 时不应支持官方 GPU-P")
	}
	if status.GPUAssignmentMode != "gpup-unsupported" {
		t.Fatalf("GPU 分配模式应为 gpup-unsupported，实际 %s", status.GPUAssignmentMode)
	}
	if !status.Ready {
		t.Fatalf("GPU 警告不应阻止 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
}

// 新增：检查项必须带“影响 / 步骤 / 命令”，否则用户只知道有问题但不知道怎么修。
func TestFailedChecksCarryGuidance(t *testing.T) {
	raw := baseRawEnvironment()
	raw.IsAdmin = false
	raw.HyperVFeatureState = "Disabled"
	raw.HyperVFunctional = false
	raw.HyperVModuleAvailable = false
	raw.VMServiceStatus = "Stopped"
	raw.VirtualizationFirmwareEnabled = false
	raw.HypervisorPresent = false

	status := evaluateEnvironment(raw)
	for _, check := range status.Checks {
		if check.Status == CheckOK {
			continue
		}
		if check.Impact == "" {
			t.Fatalf("检查项 %s 未通过但缺少影响说明", check.Title)
		}
		if len(check.FixSteps) == 0 {
			t.Fatalf("检查项 %s 未通过但缺少修复步骤", check.Title)
		}
	}
}

// 新增：启用的命令必须含有可执行内容，不能是空字符串。
func TestFixCommandsAreNonEmpty(t *testing.T) {
	raw := baseRawEnvironment()
	raw.IsAdmin = false
	raw.HyperVFeatureState = "Disabled"
	raw.HyperVFunctional = false
	raw.HyperVModuleAvailable = false
	raw.VMServiceStatus = "Stopped"

	status := evaluateEnvironment(raw)
	found := false
	for _, check := range status.Checks {
		for _, cmd := range check.Commands {
			found = true
			if strings.TrimSpace(cmd.Text) == "" {
				t.Fatalf("检查项 %s 的命令 %q 内容为空", check.Title, cmd.Label)
			}
			if strings.TrimSpace(cmd.Label) == "" {
				t.Fatalf("检查项 %s 存在没有说明的命令", check.Title)
			}
		}
	}
	if !found {
		t.Fatal("未通过项应当至少提供一条可复制命令")
	}
}

// 新增：检查项按严重程度排序，错误项必须在最前面。
func TestChecksSortedBySeverity(t *testing.T) {
	raw := baseRawEnvironment()
	raw.IsAdmin = false
	raw.TotalMemoryMB = 2048 // 触发内存错误
	raw.BestDataDriveFreeGB = 5
	raw.FirmwareMode = "Legacy"

	status := evaluateEnvironment(raw)
	if len(status.Checks) == 0 {
		t.Fatal("没有检查项")
	}
	last := -1
	for _, check := range status.Checks {
		rank := checkPriority(check.Status)
		if rank < last {
			t.Fatalf("检查项排序错误：%s(%s) 出现在更严重的项之后", check.Title, check.Status)
		}
		last = rank
	}
	if status.Checks[0].Status != CheckError {
		t.Fatalf("首项应为错误，实际 %s/%s", status.Checks[0].Title, status.Checks[0].Status)
	}
}

// 新增：内存和磁盘不足应当阻断，且给出明确数值。
func TestMemoryAndDiskBlocking(t *testing.T) {
	raw := baseRawEnvironment()
	raw.TotalMemoryMB = 2048
	raw.BestDataDriveFreeGB = 5

	status := evaluateEnvironment(raw)
	if status.Ready {
		t.Fatal("内存与磁盘均不足时不应 ready")
	}
	var memCheck, diskCheck *EnvironmentCheck
	for i := range status.Checks {
		switch status.Checks[i].ID {
		case "memory":
			memCheck = &status.Checks[i]
		case "disk":
			diskCheck = &status.Checks[i]
		}
	}
	if memCheck == nil || memCheck.Status != CheckError || !memCheck.Blocking {
		t.Fatalf("内存检查应报错并阻断，实际 %+v", memCheck)
	}
	if diskCheck == nil || diskCheck.Status != CheckError || !diskCheck.Blocking {
		t.Fatalf("磁盘检查应报错并阻断，实际 %+v", diskCheck)
	}
	if !strings.Contains(memCheck.Detail, "2048") {
		t.Fatalf("内存说明应包含实际数值：%s", memCheck.Detail)
	}
	if !strings.Contains(diskCheck.Detail, "5.0") {
		t.Fatalf("磁盘说明应包含实际可用空间：%s", diskCheck.Detail)
	}
}

// 新增：非阻断项（固件 Legacy、GPU）不应让整体变成不可用。
func TestNonBlockingChecksDoNotBlockReady(t *testing.T) {
	raw := baseRawEnvironment()
	raw.FirmwareMode = "Legacy"
	raw.SecureBootCapable = false

	status := evaluateEnvironment(raw)
	if !status.Ready {
		t.Fatalf("只有固件提示时仍应 ready，实际 %s: %+v", status.Overall, status.Checks)
	}
}

// 新增：诊断报告要包含关键事实，且不能泄露凭据。
func TestDiagnosticsReportContent(t *testing.T) {
	status := evaluateEnvironment(baseRawEnvironment())
	report := BuildDiagnosticsReport(status)
	for _, want := range []string{"TEST-PC", "Windows 11 Pro", "诊断报告", "检查明细"} {
		if !strings.Contains(report, want) {
			t.Fatalf("诊断报告缺少 %q", want)
		}
	}
	// 报告只包含设备与检查事实，不应出现实际的凭据字段名或值。
	// 注意不能简单匹配“密码”二字——修复步骤里出现“修改密码”属于正常说明。
	for _, forbidden := range []string{"password=", "token=", "passwd", "apikey"} {
		if strings.Contains(strings.ToLower(report), forbidden) {
			t.Fatalf("诊断报告不应包含敏感内容 %q", forbidden)
		}
	}
}

// 新增：AI 提示词应列出未通过项及其建议命令，便于用户直接交给 AI。
func TestAIHelperPromptIncludesFailedChecksAndCommands(t *testing.T) {
	raw := baseRawEnvironment()
	raw.HyperVFeatureState = "Disabled"
	raw.HyperVFunctional = false
	raw.VirtualizationFirmwareEnabled = false
	raw.HypervisorPresent = false

	status := evaluateEnvironment(raw)
	prompt := status.AIHelperPrompt
	for _, want := range []string{"未通过项", "已通过项", "阻塞"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("AI 提示词缺少 %q", want)
		}
	}
	if !strings.Contains(prompt, "Enable-WindowsOptionalFeature") {
		t.Fatal("AI 提示词应包含启用 Hyper-V 的命令")
	}
}

// 新增：嵌套虚拟化检查应当出现，并且只有 Build >= 17763 才判定为可用。
func TestNestedVirtualizationCheck(t *testing.T) {
	raw := baseRawEnvironment()
	status := evaluateEnvironment(raw)
	var nested *EnvironmentCheck
	for i := range status.Checks {
		if status.Checks[i].ID == "nested" {
			nested = &status.Checks[i]
			break
		}
	}
	if nested == nil {
		t.Fatal("缺少嵌套虚拟化检查项")
	}
	if nested.Status != CheckOK {
		t.Fatalf("Build 26100 应支持嵌套虚拟化，实际 %s", nested.Status)
	}
	if nested.Blocking {
		t.Fatal("嵌套虚拟化是可选能力，不应阻断裂")
	}
	if len(nested.Commands) == 0 {
		t.Fatal("嵌套虚拟化检查应提供可复制命令")
	}

	// 旧版本应给出警告而不是错误（不影响基础使用）。
	raw.BuildNumber = "17134.1"
	status = evaluateEnvironment(raw)
	for _, check := range status.Checks {
		if check.ID != "nested" {
			continue
		}
		if check.Status != CheckWarn {
			t.Fatalf("旧版本应为警告，实际 %s", check.Status)
		}
		if check.Blocking {
			t.Fatal("旧版本嵌套虚拟化不应阻断")
		}
	}
}

// 新增：嵌套虚拟化检查不能让整体 ready 变成 false。
func TestNestedCheckDoesNotBlockReady(t *testing.T) {
	raw := baseRawEnvironment()
	raw.BuildNumber = "17134.1"
	status := evaluateEnvironment(raw)
	if !status.Ready {
		t.Fatalf("嵌套虚拟化不支持不应影响整体可用，实际 %s", status.Overall)
	}
}

// 真实故障：Hyper-V 可选功能显示已启用，但 vmms 服务根本没有注册
// （本机实测：Win32_OptionalFeature InstallState=1，但 vmms.exe 与
// Hyper-V PowerShell 模块都不存在）。此时文案必须说明"重启不会修复"，
// 并给出重装组件与修复系统文件的步骤，而不是让人去启动一个不存在的服务。
func TestEvaluateEnvironmentServiceNotRegistered(t *testing.T) {
	raw := baseRawEnvironment()
	raw.HyperVFunctional = false
	raw.HyperVModuleAvailable = false
	raw.VMServiceStatus = "Absent"

	status := evaluateEnvironment(raw)
	if status.Ready {
		t.Fatal("vmms 服务缺失时不应判定为 ready")
	}

	var check *EnvironmentCheck
	for i := range status.Checks {
		if status.Checks[i].ID == "hyperv-feature" {
			check = &status.Checks[i]
			break
		}
	}
	if check == nil {
		t.Fatal("缺少 hyperv-feature 检查项")
	}
	if check.Status != CheckWarn {
		t.Fatalf("组件启用但服务缺失应为警告，实际 %s", check.Status)
	}
	if !strings.Contains(check.Detail, "没有注册 vmms") {
		t.Fatalf("详情应说明服务未注册，实际：%s", check.Detail)
	}
	if !strings.Contains(check.Impact, "重启电脑不会自动修复") {
		t.Fatalf("影响说明应指出重启无效，实际：%s", check.Impact)
	}
	if len(check.FixSteps) < 4 {
		t.Fatalf("应给出完整的修复步骤，实际 %d 条", len(check.FixSteps))
	}
	// 必须包含重装组件与系统文件修复两类命令。
	var hasReinstall, hasSfc bool
	for _, cmd := range check.Commands {
		if strings.Contains(cmd.Text, "Enable-WindowsOptionalFeature") {
			hasReinstall = true
		}
		if strings.Contains(cmd.Text, "sfc /scannow") {
			hasSfc = true
		}
	}
	if !hasReinstall || !hasSfc {
		t.Fatalf("应同时给出重装组件与系统文件修复命令，实际：%+v", check.Commands)
	}
}

// 服务已注册但停止时，仍应给出"启动服务"的常规引导，
// 不能被上面的缺失分支覆盖。
func TestEvaluateEnvironmentServiceStopped(t *testing.T) {
	raw := baseRawEnvironment()
	raw.HyperVFunctional = false
	raw.VMServiceStatus = "Stopped"

	status := evaluateEnvironment(raw)
	var check *EnvironmentCheck
	for i := range status.Checks {
		if status.Checks[i].ID == "hyperv-feature" {
			check = &status.Checks[i]
			break
		}
	}
	if check == nil {
		t.Fatal("缺少 hyperv-feature 检查项")
	}
	if strings.Contains(check.Detail, "没有注册") {
		t.Fatal("服务存在但停止时不应说成未注册")
	}
	if !strings.Contains(check.Detail, "Stopped") {
		t.Fatalf("详情应写明服务当前状态，实际：%s", check.Detail)
	}
	var hasStart bool
	for _, cmd := range check.Commands {
		if strings.Contains(cmd.Text, "Start-Service vmms") {
			hasStart = true
		}
	}
	if !hasStart {
		t.Fatal("服务停止时应给出启动服务的命令")
	}
}
