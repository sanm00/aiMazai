package feishu

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallArchive(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	dir := filepath.Join(home, ".mazai", "bin")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"../outside", "LICENSE", "lark-cli"} {
		if e := tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: 4}); e != nil {
			t.Fatal(e)
		}
		if _, e := tw.Write([]byte("test")); e != nil {
			t.Fatal(e)
		}
	}
	if e := tw.Close(); e != nil {
		t.Fatal(e)
	}
	if e := gz.Close(); e != nil {
		t.Fatal(e)
	}
	if installArchive(dir, buf.Bytes(), "wrong") == nil {
		t.Fatal("accepted broken checksum")
	}
	if _, e := executable(); e == nil {
		t.Fatal("installed unverified executable")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
	if e := installArchive(dir, buf.Bytes(), sum); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(home, ".mazai", "outside")); !os.IsNotExist(e) {
		t.Fatal("unexpected file")
	}
	path, e := executable()
	if e != nil || path != filepath.Join(dir, "lark-cli") {
		t.Fatal(path, e)
	}
	if installArchive(dir, buf.Bytes(), sum) == nil {
		t.Fatal("replaced existing file")
	}
	if e := EnsureCLI(context.Background(), filepath.Dir(dir)); e != nil {
		t.Fatal(e)
	}
}
