package socket

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// stageExecutableCopy uses a separate, exclusive file on the same filesystem.
// It rejects symlinks, empty files and non-executable regular files.
func stageExecutableCopy(sourcePath, binaryPath string) (string, error) {
	fd, err := syscall.Open(sourcePath, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("打开源程序失败: %w", err)
	}
	source := os.NewFile(uintptr(fd), sourcePath)
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return "", fmt.Errorf("检查源程序失败: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("源程序无效或不可执行")
	}
	dest, err := os.CreateTemp(filepath.Dir(binaryPath), "."+filepath.Base(binaryPath)+".rollback-*")
	if err != nil {
		return "", err
	}
	name := dest.Name()
	success := false
	defer func() {
		if !success {
			_ = dest.Close()
			_ = os.Remove(name)
		}
	}()
	n, err := io.Copy(dest, source)
	if err != nil {
		return "", err
	}
	if n != info.Size() {
		return "", fmt.Errorf("复制程序长度异常")
	}
	if err = dest.Chmod(info.Mode().Perm()); err != nil {
		return "", err
	}
	if err = dest.Sync(); err != nil {
		return "", err
	}
	if err = dest.Close(); err != nil {
		return "", err
	}
	success = true
	return name, nil
}

// Stage the target and current executable before stopping. If starting the
// target fails, the current executable is an independent recovery candidate.
func stageAgentRollback(binaryPath string) (string, string, error) {
	target, err := stageExecutableCopy(binaryPath+".old", binaryPath)
	if err != nil {
		return "", "", fmt.Errorf("准备回退版本失败: %w", err)
	}
	recovery, err := stageExecutableCopy(binaryPath, binaryPath)
	if err != nil {
		_ = os.Remove(target)
		return "", "", fmt.Errorf("准备当前版本备份失败: %w", err)
	}
	return target, recovery, nil
}
