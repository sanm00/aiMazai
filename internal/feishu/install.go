package feishu

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// Archive digests from @larksuite/cli 1.0.101 checksums.txt. Keep the
// version, archive names and hashes pinned together.
const larkVersion = "1.0.101"

var larkHashes = map[string]string{
	"arm64": "c59d07d9de7e3179c29129c2d5334abc6820b2ae656d99f60b0a653c835e58d8",
	"amd64": "c87827a0fc615465d40a891b21cc1699da882bd567691b1a757fe2cbb4865c2b",
}

func executable() (string, error) {
	if bin, err := exec.LookPath("lark-cli"); err == nil {
		return bin, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return exec.LookPath(filepath.Join(home, ".mazai", "bin", "lark-cli"))
}

func EnsureCLI(ctx context.Context, dir string) error {
	if _, err := executable(); err == nil {
		return nil
	}
	digest := larkHashes[runtime.GOARCH]
	if runtime.GOOS != "darwin" || digest == "" {
		return errors.New("当前平台不支持自动安装飞书 CLI")
	}
	dest := filepath.Join(dir, "bin")
	if err := os.Mkdir(dest, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if st, err := os.Lstat(dest); err != nil || !st.IsDir() {
		return errors.New("马仔 bin 目录不可用")
	}
	fmt.Fprintln(os.Stderr, "正在下载并校验飞书 CLI", larkVersion)
	file := "lark-cli-" + larkVersion + "-darwin-" + runtime.GOARCH + ".tar.gz"
	// The same two sources used by the official installer. A checksum
	// mismatch is fatal. Never run an installer fetched from the network.
	for _, base := range []string{"https://github.com/larksuite/cli/releases/download/v", "https://registry.npmmirror.com/-/binary/lark-cli/v"} {
		data, err := download(ctx, base+larkVersion+"/"+file)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return installArchive(dest, data, digest)
		}
	}
	return errors.New("飞书 CLI 下载失败，请检查网络后重新运行 mazai channels init feishu，或手动安装官方 lark-cli")
}

func download(ctx context.Context, url string) ([]byte, error) {
	client := http.Client{Timeout: 45 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 4 {
			return errors.New("无效的下载重定向")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	const max = 64 << 20
	if resp.StatusCode != http.StatusOK || resp.ContentLength > max {
		return nil, errors.New("下载不可用")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || len(data) > max {
		return nil, errors.New("下载不完整")
	}
	return data, nil
}

func installArchive(dir string, data []byte, digest string) error {
	if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return errors.New("飞书 CLI 压缩包 SHA-256 不匹配，已停止安装")
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		entry, err := tr.Next()
		if err != nil {
			return fmt.Errorf("读取飞书 CLI 压缩包失败 %w", err)
		}
		if entry.Name != "lark-cli" {
			continue
		}
		if entry.Typeflag != tar.TypeReg || entry.Size <= 0 || entry.Size > 128<<20 {
			return errors.New("无效的飞书 CLI 文件")
		}
		tmp, err := os.CreateTemp(dir, ".lark-cli-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		_, err = io.CopyN(tmp, tr, entry.Size)
		if closeErr := tmp.Close(); err != nil {
			return err
		} else if closeErr != nil {
			return closeErr
		}
		if err = os.Chmod(tmp.Name(), 0700); err != nil {
			return err
		}
		// Refuse to overwrite an unrelated file or follow a symlink.
		return os.Link(tmp.Name(), filepath.Join(dir, "lark-cli"))
	}
}

// Login delegates all credentials and approval to the official interactive CLI.
// Never create or switch accounts to repair an existing Mazai binding.
func Login(ctx context.Context) error {
	bin, err := executable()
	if err != nil {
		return err
	}
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
		return cmd.Run()
	}
	c := Client{bin: bin}
	if _, err = c.who(ctx, "bot"); err != nil {
		if err = run("config", "init"); err != nil {
			return errors.New("飞书应用配置未完成，请重新运行 mazai channels init feishu")
		}
	}
	if err = run("auth", "login"); err != nil {
		return errors.New("飞书登录未完成，请重新运行 mazai channels init feishu")
	}
	return nil
}
