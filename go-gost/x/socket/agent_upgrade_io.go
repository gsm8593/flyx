package socket

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const maxAgentUpgradeBytes int64 = 256 << 20
const agentUpgradeDownloadTimeout = 4 * time.Minute

// downloadAgentUpgrade writes to an exclusive same-filesystem staging file.
// It removes incomplete files on every failure and returns the streamed SHA-256.
func downloadAgentUpgrade(ctx context.Context, client *http.Client, url, binaryPath string, maxBytes int64, progress func(int64, int64)) (string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", nil, fmt.Errorf("创建下载请求失败: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("下载升级包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("下载升级包失败, HTTP状态码: %d", resp.StatusCode)
	}
	if maxBytes <= 0 || resp.ContentLength > maxBytes {
		return "", nil, fmt.Errorf("升级包超过大小限制")
	}
	f, err := os.CreateTemp(filepath.Dir(binaryPath), "."+filepath.Base(binaryPath)+".upgrade-*")
	if err != nil {
		return "", nil, fmt.Errorf("创建临时文件失败: %w", err)
	}
	path := f.Name()
	keep := false
	defer func() {
		if !keep {
			_ = f.Close()
			_ = os.Remove(path)
		}
	}()
	h := sha256.New()
	buf := make([]byte, 32*1024)
	var nbytes int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if int64(n) > maxBytes-nbytes {
				return "", nil, fmt.Errorf("升级包超过大小限制")
			}
			written, err := f.Write(buf[:n])
			if err != nil {
				return "", nil, fmt.Errorf("写入升级包失败: %w", err)
			}
			if written != n {
				return "", nil, io.ErrShortWrite
			}
			_, _ = h.Write(buf[:n])
			nbytes += int64(n)
			if progress != nil {
				progress(nbytes, resp.ContentLength)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", nil, fmt.Errorf("读取升级包失败: %w", readErr)
		}
	}
	if nbytes == 0 {
		return "", nil, fmt.Errorf("下载的升级包为空")
	}
	if err := f.Close(); err != nil {
		return "", nil, fmt.Errorf("关闭升级包失败: %w", err)
	}
	keep = true
	return path, h.Sum(nil), nil
}

// Write a same-directory temporary backup and rename it only after a complete copy.
func backupAgentBeforeUpgrade(binaryPath string) error {
	source, err := os.Open(binaryPath)
	if err != nil {
		return fmt.Errorf("读取原程序失败: %w", err)
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("原程序不是普通文件")
	}
	dst, err := os.CreateTemp(filepath.Dir(binaryPath), "."+filepath.Base(binaryPath)+".backup-*")
	if err != nil {
		return fmt.Errorf("创建备份失败: %w", err)
	}
	name := dst.Name()
	defer os.Remove(name)
	if _, err = io.Copy(dst, source); err != nil {
		_ = dst.Close()
		return fmt.Errorf("写入备份失败: %w", err)
	}
	if err = dst.Chmod(info.Mode().Perm()); err != nil {
		_ = dst.Close()
		return fmt.Errorf("设置备份权限失败: %w", err)
	}
	if err = dst.Sync(); err != nil {
		_ = dst.Close()
		return fmt.Errorf("同步备份失败: %w", err)
	}
	if err = dst.Close(); err != nil {
		return fmt.Errorf("关闭备份失败: %w", err)
	}
	if err = os.Rename(name, binaryPath+".old"); err != nil {
		return fmt.Errorf("保存备份失败: %w", err)
	}
	return nil
}
