package security

import (
	"net/netip"
	"testing"
)

func TestValidateOutboundURL_IPv6ZoneIDBlocked(t *testing.T) {
	// 携带 IPv6 Zone ID 的 AWS 元数据地址和链路本地地址均应被拦截
	cases := []string{
		"http://[fd00:ec2::254%25eth0]/latest/meta-data",
		"http://[fe80::1%25eth0]/v1",
	}
	for _, raw := range cases {
		if _, err := ValidateOutboundURL(raw, "测试地址"); err == nil {
			t.Fatalf("期望拒绝携带 Zone ID 的危险 IPv6 地址 %q，但被放行", raw)
		}
	}

	if err := checkIPSafety(netip.MustParseAddr("fd00:ec2::254%eth0"), "测试地址"); err == nil {
		t.Fatalf("checkIPSafety 应剥离 Zone ID 并拒绝 %s", "fd00:ec2::254%eth0")
	}
}
