package vault

import (
	"path/filepath"
	"testing"
)

func TestStoreRenameCredential(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save("old-vm", "Administrator", "TEST", "secret-password"); err != nil {
		t.Fatal(err)
	}

	moved, err := store.Rename("old-vm", "new-vm")
	if err != nil {
		t.Fatal(err)
	}
	if !moved {
		t.Fatal("旧名称存在时应返回 moved=true")
	}
	if _, ok := store.Get("old-vm"); ok {
		t.Fatal("改名后不应再保留旧名称的凭据")
	}
	secret, ok := store.Get("new-vm")
	if !ok {
		t.Fatal("新名称没有继承凭据")
	}
	if secret.Username != "Administrator" || secret.Domain != "TEST" || secret.Password != "secret-password" {
		t.Fatalf("改名后的凭据不对: %+v", secret)
	}

	// 目标名称已有凭据时不能覆盖。
	if _, err := store.Save("another-vm", "OtherUser", "", "other-password"); err != nil {
		t.Fatal(err)
	}
	moved, err = store.Rename("new-vm", "another-vm")
	if err != nil {
		t.Fatal(err)
	}
	if moved {
		t.Fatal("目标名称已有凭据时不应覆盖")
	}
	secret, _ = store.Get("another-vm")
	if secret.Username != "OtherUser" {
		t.Fatalf("目标凭据被覆盖了: %+v", secret)
	}
}
