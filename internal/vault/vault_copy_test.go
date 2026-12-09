package vault

import (
	"path/filepath"
	"testing"
)

func TestStoreCopyCredential(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save("source-vm", "Administrator", "TEST", "secret-password"); err != nil {
		t.Fatal(err)
	}

	copied, err := store.Copy("source-vm", "target-vm")
	if err != nil {
		t.Fatal(err)
	}
	if !copied {
		t.Fatal("源凭据存在时应返回 copied=true")
	}
	secret, ok := store.Get("target-vm")
	if !ok {
		t.Fatal("目标虚拟机没有复制到凭据")
	}
	if secret.Username != "Administrator" || secret.Domain != "TEST" || secret.Password != "secret-password" {
		t.Fatalf("复制后的凭据不对: %+v", secret)
	}

	// 不存在的源凭据应安静返回 false，而不是报错。
	copied, err = store.Copy("missing-vm", "another-vm")
	if err != nil || copied {
		t.Fatalf("源凭据不存在时不应复制: copied=%v err=%v", copied, err)
	}
}
