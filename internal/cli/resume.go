package cli

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"mazai/internal/bridge"
)

// One new local secret per service lifetime. Only the MAC for the specific
// operation goes over the Unix socket. Neither is returned in CLI output.
func newResumeKey(dir string) ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".resume-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(key)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	return key, os.Rename(f.Name(), filepath.Join(dir, "resume.key"))
}

func readResumeKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, "resume.key")
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() != 32 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return nil, errors.New("本地接续文件权限或格式异常")
	}
	return os.ReadFile(path)
}

func needsProof(r bridge.Request) bool {
	return r.Op == "request_status" || r.Op == "wait" || (r.Op == "cancel" && r.ID != "") || r.Grant != ""
}

func proof(key []byte, r bridge.Request) []byte {
	mac := hmac.New(sha256.New, key)
	for _, field := range []string{r.Op, r.Agent, r.Session, r.ID} {
		mac.Write([]byte(field))
		mac.Write([]byte{0})
	}
	if r.Grant != "" {
		mac.Write([]byte(r.Grant))
	}
	return mac.Sum(nil)
}
