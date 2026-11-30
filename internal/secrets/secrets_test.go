package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jove.key")
	b, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", info.Mode().Perm())
	}
	sealed, err := b.Seal([]byte("ghr_secret"))
	if err != nil || bytes.Contains(sealed, []byte("ghr_secret")) {
		t.Fatalf("sealed = %q, %v", sealed, err)
	}

	again, err := LoadOrCreate(path) // the same key comes back
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := again.Open(sealed); err != nil || string(plain) != "ghr_secret" {
		t.Fatalf("open = %q, %v", plain, err)
	}

	other, _ := New(bytes.Repeat([]byte{1}, 32))
	if _, err := other.Open(sealed); err == nil {
		t.Fatal("a different key opened the value")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := again.Open(sealed); err == nil {
		t.Fatal("a tampered value opened")
	}
}
