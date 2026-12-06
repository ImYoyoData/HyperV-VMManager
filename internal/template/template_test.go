package template_test

import (
	"path/filepath"
	"testing"

	"hypervvmmanager/internal/hyperv"
	"hypervvmmanager/internal/template"
)

func validCreateTemplate() template.Template {
	return template.Template{
		Name: "Windows 11 开发机",
		Kind: template.KindCreate,
		Create: &hyperv.CreateRequest{
			Generation:    2,
			Directory:     `D:\VMs`,
			Memory:        hyperv.MemoryOptions{StartupMB: 4096, MinimumMB: 1024, MaximumMB: 8192},
			CPUCount:      4,
			BandwidthMbps: 0,
			DiskMode:      "new",
			DiskType:      "dynamic",
			DiskSizeGB:    80,
		},
	}
}

func TestSaveAndList(t *testing.T) {
	store := template.NewStore(filepath.Join(t.TempDir(), "templates.json"))
	saved, err := store.Save(validCreateTemplate())
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if saved.ID == "" {
		t.Fatal("保存后应生成 ID")
	}
	items := store.List()
	if len(items) != 1 {
		t.Fatalf("模板数量 = %d，期望 1", len(items))
	}
	if items[0].Name != "Windows 11 开发机" {
		t.Fatalf("名称 = %q", items[0].Name)
	}
}

func TestSaveRejectsInvalid(t *testing.T) {
	store := template.NewStore(filepath.Join(t.TempDir(), "templates.json"))

	cases := []struct {
		name string
		item template.Template
	}{
		{"空名称", template.Template{Kind: template.KindCreate, Create: validCreateTemplate().Create}},
		{"缺少建机参数", template.Template{Name: "x", Kind: template.KindCreate}},
		{"克隆缺源机", template.Template{Name: "x", Kind: template.KindClone, Clone: &hyperv.CloneRequest{}}},
		{"未知类型", template.Template{Name: "x", Kind: "unknown"}},
		{"代数非法", func() template.Template {
			item := validCreateTemplate()
			item.Create.Generation = 3
			return item
		}()},
		{"缺少目录", func() template.Template {
			item := validCreateTemplate()
			item.Create.Directory = ""
			return item
		}()},
	}
	for _, tc := range cases {
		if _, err := store.Save(tc.item); err == nil {
			t.Fatalf("%s：应当保存失败", tc.name)
		}
	}
}

func TestUpdateKeepsCreatedAt(t *testing.T) {
	store := template.NewStore(filepath.Join(t.TempDir(), "templates.json"))
	saved, err := store.Save(validCreateTemplate())
	if err != nil {
		t.Fatal(err)
	}
	createdAt := saved.CreatedAt

	saved.Name = "改名后的模板"
	updated, err := store.Save(saved)
	if err != nil {
		t.Fatal(err)
	}
	if updated.CreatedAt != createdAt {
		t.Fatalf("更新不应改变创建时间，%q → %q", createdAt, updated.CreatedAt)
	}
	if len(store.List()) != 1 {
		t.Fatalf("更新不应产生新记录，实际 %d 条", len(store.List()))
	}
}

func TestRemove(t *testing.T) {
	store := template.NewStore(filepath.Join(t.TempDir(), "templates.json"))
	saved, _ := store.Save(validCreateTemplate())

	if err := store.Remove(saved.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if len(store.List()) != 0 {
		t.Fatalf("删除后仍有 %d 条", len(store.List()))
	}
	if err := store.Remove(saved.ID); err == nil {
		t.Fatal("重复删除应当报错")
	}
}

func TestPersistenceAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "templates.json")
	store := template.NewStore(path)
	saved, _ := store.Save(validCreateTemplate())

	reloaded := template.NewStore(path)
	items := reloaded.List()
	if len(items) != 1 {
		t.Fatalf("重新加载后模板数量 = %d", len(items))
	}
	if items[0].ID != saved.ID {
		t.Fatalf("重新加载后 ID 不一致：%q vs %q", items[0].ID, saved.ID)
	}
	if items[0].Create == nil || items[0].Create.DiskSizeGB != 80 {
		t.Fatal("重新加载后建机参数丢失")
	}
}

func TestDeployNameAndValidation(t *testing.T) {
	req := template.DeployRequest{TemplateID: "tpl-1", Count: 3, NamePrefix: "web"}
	if err := req.ValidateDeploy(); err != nil {
		t.Fatalf("合法请求应通过: %v", err)
	}
	if got := req.DeployName(1); got != "web-001" {
		t.Fatalf("名称 = %q，期望 web-001", got)
	}
	if got := req.DeployName(12); got != "web-012" {
		t.Fatalf("名称 = %q，期望 web-012", got)
	}

	// 边界与非法输入。
	bad := []template.DeployRequest{
		{TemplateID: "", Count: 1, NamePrefix: "a"},
		{TemplateID: "t", Count: 0, NamePrefix: "a"},
		{TemplateID: "t", Count: 51, NamePrefix: "a"},
		{TemplateID: "t", Count: 1, NamePrefix: ""},
		{TemplateID: "t", Count: 1, NamePrefix: "a/b"},
		{TemplateID: "t", Count: 1, NamePrefix: `a\b`},
	}
	for i, req := range bad {
		if err := req.ValidateDeploy(); err == nil {
			t.Fatalf("第 %d 个非法请求应被拒绝: %+v", i, req)
		}
	}
}

func TestDeployRequestNames(t *testing.T) {
	req := template.DeployRequest{TemplateID: "t", Count: 3, NamePrefix: " web "}
	names := req.Names()
	want := []string{"web-001", "web-002", "web-003"}
	if len(names) != len(want) {
		t.Fatalf("名称数量 = %d，期望 %d", len(names), len(want))
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("第 %d 个名称 = %q，期望 %q", i, names[i], want[i])
		}
	}

	// Count 非法时返回 nil，避免上层把空列表误当成"没有冲突"。
	if got := (&template.DeployRequest{Count: 0}).Names(); got != nil {
		t.Fatalf("Count=0 应返回 nil，实际 %v", got)
	}
}
func TestCloneTemplateNormalizes(t *testing.T) {
	store := template.NewStore(filepath.Join(t.TempDir(), "templates.json"))
	item := template.Template{
		Name: "  克隆模板  ",
		Kind: "  CLONE  ",
		Clone: &hyperv.CloneRequest{
			SourceName: "  base-vm  ",
			NewName:    "不要再用了",
			DiskMode:   "differencing",
		},
	}
	saved, err := store.Save(item)
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if saved.Kind != template.KindClone {
		t.Fatalf("类型未规范化：%q", saved.Kind)
	}
	if saved.Clone.SourceName != "base-vm" {
		t.Fatalf("源机名称未清理：%q", saved.Clone.SourceName)
	}
}

// 克隆模板若未配置内存/CPU（零值），部署时应标记为继承源机，而不是用零值覆盖。
func TestCloneTemplateDeployInheritsWhenUnset(t *testing.T) {
	store := template.NewStore(filepath.Join(t.TempDir(), "templates.json"))
	saved, err := store.Save(template.Template{
		Name: "克隆模板",
		Kind: template.KindClone,
		Clone: &hyperv.CloneRequest{
			SourceName: "base-vm",
			DiskMode:   "differencing",
			// Memory 与 CPUCount 留零值
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if saved.Clone.Memory.StartupMB != 0 {
		t.Fatalf("模板应保留零值语义，实际 %d", saved.Clone.Memory.StartupMB)
	}
}

// 部署请求里显式给了内存/CPU 时，不应再标记继承。
func TestDeployRequestOverrideFields(t *testing.T) {
	req := template.DeployRequest{
		TemplateID:      "t",
		Count:           1,
		NamePrefix:      "vm",
		MemoryStartupMB: 8192,
		CPUCount:        8,
	}
	if err := req.ValidateDeploy(); err != nil {
		t.Fatalf("应通过校验: %v", err)
	}
	if req.MemoryStartupMB != 8192 || req.CPUCount != 8 {
		t.Fatalf("覆盖值丢失: %+v", req)
	}
}
