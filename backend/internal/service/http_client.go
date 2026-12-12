package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"smartgrader/backend/internal/security"
)

// NormalizeOpenAIBaseURL normalizes an OpenAI-compatible base URL (such as LM Studio,
// Ollama, vLLM, DeepSeek, or OpenAI) so that:
//   - trailing slashes, `/chat/completions`, and `/models` are stripped;
//   - a bare host:port without path (e.g. `http://127.0.0.1:1234`) automatically gets `/v1`
//     appended so LM Studio / OpenAI-compatible endpoints work out of the box.
func NormalizeOpenAIBaseURL(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return ""
	}
	for _, suffix := range []string{"/chat/completions", "/models"} {
		if len(base) >= len(suffix) && strings.EqualFold(base[len(base)-len(suffix):], suffix) {
			base = strings.TrimRight(base[:len(base)-len(suffix)], "/")
		}
	}
	parsed, err := url.Parse(base)
	if err == nil && parsed.Host != "" {
		if parsed.Path == "" || parsed.Path == "/" {
			parsed.Path = "/v1"
			return strings.TrimRight(parsed.String(), "/")
		}
	}
	return base
}

// isLocalOrLANHost reports whether host is localhost, loopback, or a private LAN IP.
// Local/LAN hosts should bypass HTTP_PROXY/HTTPS_PROXY so local LM Studio / Ollama
// connections are never hijacked by system proxy tools (e.g. Clash/v2ray).
func isLocalOrLANHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.Trim(host, "[]")))
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		return true
	}
	addr, err := netip.ParseAddr(h)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// proxyFuncBypassLocal bypasses environment proxies for localhost/loopback/LAN hosts,
// while respecting HTTP_PROXY/HTTPS_PROXY for public remote APIs.
func proxyFuncBypassLocal(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && isLocalOrLANHost(req.URL.Hostname()) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

// dialContextIPv4First dials localhost via 127.0.0.1 (IPv4) first before falling back
// to [::1] (IPv6). On Windows, `localhost` often resolves to `::1` first while LM Studio
// binds `127.0.0.1:1234` (IPv4 only), causing spurious connection-refused errors.
func dialContextIPv4First(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err == nil && strings.EqualFold(host, "localhost") && (network == "tcp" || network == "") {
			conn, err4 := dialer.DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", port))
			if err4 == nil {
				return conn, nil
			}
			conn6, err6 := dialer.DialContext(ctx, "tcp6", net.JoinHostPort("::1", port))
			if err6 == nil {
				return conn6, nil
			}
			return nil, fmt.Errorf("localhost IPv4(127.0.0.1:%s) 与 IPv6([::1]:%s) 均连接失败: %w", port, port, err4)
		}
		if err == nil && host != "" {
			// 建连阶段再次校验解析后的实际 IP，阻断 DNS Rebinding 与校验期 DNS 超时绕过 SSRF 防护
			if parsedIP, parseErr := netip.ParseAddr(host); parseErr == nil {
				if secErr := security.CheckIPSafety(parsedIP, "出站请求地址"); secErr != nil {
					return nil, secErr
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(parsedIP.Unmap().String(), port))
			}
			ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if lookupErr != nil {
				return nil, lookupErr
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("无法解析目标主机 %s", host)
			}
			for _, ip := range ips {
				if secErr := security.CheckIPSafety(ip, "出站请求地址"); secErr != nil {
					return nil, secErr
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		}
		return dialer.DialContext(ctx, network, addr)
	}
}

var sharedOutboundTransport = func() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		Proxy:                 proxyFuncBypassLocal,
		DialContext:           dialContextIPv4First(dialer),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}
}()

// NewOutboundHTTPClient constructs an *http.Client reusing the package-level shared Transport
// (preserving TCP/Keep-Alive pools) and allowing safe same-host 307/308 redirects (up to 3 hops).
func NewOutboundHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: sharedOutboundTransport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) == 0 || len(via) > 3 {
				return http.ErrUseLastResponse
			}
			prev := via[len(via)-1]
			if req.Response != nil && (req.Response.StatusCode == http.StatusTemporaryRedirect || req.Response.StatusCode == http.StatusPermanentRedirect) {
				// 禁止 HTTPS -> HTTP 协议降级重定向，避免 Authorization / API Key 明文泄露
				if strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
					return http.ErrUseLastResponse
				}
				if strings.EqualFold(req.URL.Host, prev.URL.Host) {
					return nil
				}
			}
			return http.ErrUseLastResponse
		},
	}
}

// DiagnoseConnectError turns raw Go net/http errors into actionable Chinese diagnostic hints.
func DiagnoseConnectError(endpoint string, err error) string {
	if err == nil {
		return ""
	}
	raw := err.Error()
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "connection refused") || strings.Contains(low, "actively refused") || strings.Contains(low, "connectex"):
		return fmt.Sprintf("连接被拒绝（%s）：请确认 LM Studio / 本地模型服务已启动 Local Server，且端口号与地址一致。原始错误：%s", endpoint, raw)
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return fmt.Sprintf("连接超时（%s）：服务响应过慢或端口被防火墙拦截。原始错误：%s", endpoint, raw)
	case strings.Contains(low, "no such host"):
		return fmt.Sprintf("域名/主机名无法解析（%s）：请检查地址拼写或改用 IP（如 http://127.0.0.1:1234/v1）。原始错误：%s", endpoint, raw)
	default:
		return fmt.Sprintf("无法连接服务（%s）：%s", endpoint, raw)
	}
}
