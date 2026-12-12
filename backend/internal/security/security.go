package security

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	blockedMetadataHosts = map[string]struct{}{
		"169.254.169.254":          {},
		"100.100.100.200":          {},
		"metadata.google.internal": {},
		"metadata":                 {},
		"fd00:ec2::254":            {},
	}
	alibabaMetadataIP = netip.MustParseAddr("100.100.100.200")
	awsIPv6MetadataIP = netip.MustParseAddr("fd00:ec2::254")
	numericLabelRe    = regexp.MustCompile(`^(?:0x[0-9a-f]+|0[0-7]*|[1-9]\d*)$`)
)

// MaskSecret masks an API secret for display.
// Returns "" if empty, "****" if len<=8, else first 4 + "****" + last 4.
func MaskSecret(secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= 8 {
		return "****"
	}
	return string(runes[:4]) + "****" + string(runes[len(runes)-4:])
}

// IsMaskedPlaceholder reports whether val is empty or contains a masked placeholder ("****").
func IsMaskedPlaceholder(val string) bool {
	v := strings.TrimSpace(val)
	return v == "" || strings.Contains(v, "****")
}

// ValidateOutboundURL validates an outbound HTTP/HTTPS URL against SSRF to cloud metadata
// and obfuscated IP bypasses, while allowing localhost, 127.0.0.1, and LAN private IPs.
func ValidateOutboundURL(rawURL, fieldName string) (string, error) {
	if fieldName == "" {
		fieldName = "URL"
	}
	uStr := strings.TrimSpace(rawURL)
	if uStr == "" {
		return "", fmt.Errorf("%s 仅支持合法的 http/https 地址", fieldName)
	}

	parsed, err := url.Parse(uStr)
	if err != nil {
		return "", fmt.Errorf("%s 仅支持合法的 http/https 地址", fieldName)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%s 仅支持合法的 http/https 地址", fieldName)
	}
	if parsed.User != nil {
		return "", fmt.Errorf("%s 禁止在 URL 中内嵌用户名或密码凭据", fieldName)
	}

	hostname := parsed.Hostname()
	if hostname == "" {
		return "", fmt.Errorf("%s 仅支持合法的 http/https 地址", fieldName)
	}

	host := strings.ToLower(strings.TrimRight(strings.Trim(hostname, "[]"), "."))
	if host == "" {
		return "", fmt.Errorf("%s 禁止指向云元数据地址", fieldName)
	}
	if _, blocked := blockedMetadataHosts[host]; blocked || strings.HasSuffix(host, ".metadata.google.internal") {
		return "", fmt.Errorf("%s 禁止指向云元数据地址", fieldName)
	}

	if err := rejectObfuscatedIPv4Host(host, fieldName); err != nil {
		return "", err
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if err := checkIPSafety(addr, fieldName); err != nil {
			return "", err
		}
	} else {
		// 对域名执行短超时 DNS 解析，阻断指向云元数据或链路本地地址的解析结果
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host); lookupErr == nil {
			for _, resolved := range ips {
				if err := checkIPSafety(resolved, fieldName); err != nil {
					return "", err
				}
			}
		}
	}

	return uStr, nil
}

func rejectObfuscatedIPv4Host(host, fieldName string) error {
	parts := strings.Split(host, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return nil
	}
	for _, p := range parts {
		if !numericLabelRe.MatchString(p) {
			return nil
		}
	}
	isObfuscated := len(parts) != 4
	if !isObfuscated {
		for _, p := range parts {
			if strings.HasPrefix(p, "0x") || (len(p) > 1 && strings.HasPrefix(p, "0")) {
				isObfuscated = true
				break
			}
		}
	}
	if isObfuscated {
		return fmt.Errorf("%s 禁止使用八进制、十六进制、整数或简写混淆 IP 格式", fieldName)
	}
	return nil
}

// CheckIPSafety 校验目标 IP 是否属于云元数据、链路本地、多播或未指定保留地址。
func CheckIPSafety(addr netip.Addr, fieldName string) error {
	return checkIPSafety(addr, fieldName)
}

func checkIPSafety(addr netip.Addr, fieldName string) error {
	addr = addr.Unmap().WithZone("")
	if addr == alibabaMetadataIP || addr == awsIPv6MetadataIP {
		return fmt.Errorf("%s 禁止指向云元数据地址", fieldName)
	}
	if _, blocked := blockedMetadataHosts[addr.String()]; blocked {
		return fmt.Errorf("%s 禁止指向云元数据或未指定地址", fieldName)
	}
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return fmt.Errorf("%s 禁止指向链路本地或保留网段地址", fieldName)
	}
	return nil
}

// IsValidImageMagic checks the file header magic bytes for common image formats.
func IsValidImageMagic(head []byte) bool {
	if len(head) < 12 {
		return false
	}
	if bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}) {
		return true
	}
	if bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return true
	}
	if bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")) {
		return true
	}
	if bytes.HasPrefix(head, []byte("BM")) {
		return true
	}
	if bytes.HasPrefix(head, []byte("GIF87a")) || bytes.HasPrefix(head, []byte("GIF89a")) {
		return true
	}
	return false
}

// resolvePathWithSymlinks 解析路径中的符号链接；若目标尚不存在，则解析最近已存在的祖先目录再拼接相对后缀。
func resolvePathWithSymlinks(absPath string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		return resolved, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	cur := absPath
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return absPath, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...), nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
}

// AssertSafeStoragePath ensures target resolves strictly inside storageRoot (resolving symlinks and rejecting root itself).
func AssertSafeStoragePath(target, storageRoot string) (string, error) {
	absRoot, err := filepath.Abs(storageRoot)
	if err != nil {
		return "", fmt.Errorf("非法存储根目录")
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("非法文件路径访问")
	}
	realRoot, err := resolvePathWithSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("非法存储根目录")
	}
	realTarget, err := resolvePathWithSymlinks(absTarget)
	if err != nil {
		return "", fmt.Errorf("非法文件路径访问")
	}
	rel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("非法文件路径访问")
	}
	return realTarget, nil
}

// SanitizeExcelCell prefixes potentially dangerous Excel/CSV formula strings with a single quote.
func SanitizeExcelCell(value string) string {
	if value == "" {
		return value
	}
	first := value[0]
	if first == '\t' || first == '\r' || first == '\n' {
		return "'" + value
	}
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if len(trimmed) > 0 {
		switch trimmed[0] {
		case '=', '+', '-', '@':
			return "'" + value
		}
	}
	return value
}
