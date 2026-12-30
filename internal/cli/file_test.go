package cli

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mazai/internal/bridge"
)

func TestFileInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(path, []byte{0, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"send", "--to", "me", "--file", path, "body"}, {"send", "--to", "me", "--file", path, "--stdin"}, {"send", "--to", "me", "--file", dir}, {"send", "--to", "me", "--file", path + ".link"}, {"send", "--to", "me", "--file", "https://example.invalid/file"}, {"send", "--to", "me", "--file", ""}, {"send", "--to", "me", "--stdin"}} {
		if _, err := parse(args, bytes.NewReader([]byte{255})); err == nil {
			t.Fatal(args)
		}
	}
	r, err := parse([]string{"send", "--file", path, "--to", "me"}, nil)
	if err != nil || r.File.Name != "report.pdf" || !bytes.Equal(r.File.Data, []byte{0, 255}) {
		t.Fatal(r, err)
	}
	for _, size := range []int64{0, bridge.FileLimit + 1} {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		if _, err := parse([]string{"send", "--to", "me", "--file", path}, nil); err == nil {
			t.Fatal(size)
		}
	}
}

func TestServiceOnlyAcceptsCurrentRoutes(t *testing.T) {
	for _, path := range []string{"/", "/v4/", "/v5/", apiPath} {
		r := httptest.NewRequest("POST", path, bytes.NewBufferString(`{"Op":"status"}`))
		var req bridge.Request
		if ok := readRequest(httptest.NewRecorder(), r, &req); ok != (path == apiPath) {
			t.Fatalf("path %q accepted=%v", path, ok)
		}
	}
}

func TestMentionRouteRequiresExplicitMentions(t *testing.T) {
	for _, tc := range []struct {
		path, body string
		ok         bool
	}{
		{apiPath, `{"Op":"send","mentions":["张三"]}`, false},
		{apiPath + "mention", `{"Op":"send","mentions":["张三"]}`, true},
		{apiPath + "mention", `{"Op":"send"}`, false},
		{apiPath + "mention", `{"Op":"stop","mentions":["张三"]}`, false},
	} {
		r := httptest.NewRequest("POST", tc.path, bytes.NewBufferString(tc.body))
		var req bridge.Request
		if ok := readRequest(httptest.NewRecorder(), r, &req); ok != tc.ok {
			t.Fatalf("%+v accepted=%v", tc, ok)
		}
	}
}
