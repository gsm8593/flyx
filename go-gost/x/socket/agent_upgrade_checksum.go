package socket

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// verifyAgentUpgradeChecksum requires a complete, valid SHA-256 manifest.
// A checksum alone does not authenticate the download's publisher.
func verifyAgentUpgradeChecksum(client *http.Client, checksumURL string, actual []byte) error {
	if strings.TrimSpace(checksumURL) == "" {
		return fmt.Errorf("校验地址为空")
	}
	resp, err := client.Get(checksumURL)
	if err != nil {
		return fmt.Errorf("获取校验文件失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("校验文件 HTTP 状态码: %d", resp.StatusCode)
	}
	const maxChecksumBytes = 4096
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumBytes+1))
	if err != nil {
		return fmt.Errorf("读取校验文件失败: %w", err)
	}
	if len(body) > maxChecksumBytes {
		return fmt.Errorf("校验文件过大")
	}
	fields := strings.Fields(string(body))
	if len(fields) == 0 || len(fields[0]) != sha256.Size*2 {
		return fmt.Errorf("校验文件格式无效")
	}
	expected, err := hex.DecodeString(fields[0])
	if err != nil || len(expected) != sha256.Size {
		return fmt.Errorf("校验文件格式无效")
	}
	if len(actual) != sha256.Size || subtle.ConstantTimeCompare(expected, actual) != 1 {
		return fmt.Errorf("SHA-256 不匹配")
	}
	return nil
}
