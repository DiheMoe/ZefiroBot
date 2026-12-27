package publicaddr

import "net/netip"

// IPv6 只放行 2000::/3，也就是已经分配的公网单播地址，所以本机、链路本地、fc00::/7 和 NAT64 的 64:ff9b::/96 都过不去。
var publicV6 = netip.MustParsePrefix("2000::/3")

// IsGlobalUnicast 和 IsPrivate 挡住本机、链路本地、组播和 RFC 1918 的内网地址，这里是它们不管的特殊网段。
var denied = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2002::/16"),
}

// 云厂商的元数据地址 169.254.169.254 是链路本地地址，由 IsGlobalUnicast 挡住，阿里云的 100.100.100.200 在 100.64.0.0/10 里。
// 2001::/23 里有 Teredo，2002::/16 是 6to4，这两种地址里都嵌着一个 IPv4 地址，可以指向内网。
func Is(ip netip.Addr) bool {
	// ::ffff:10.0.0.1 这样的地址和 10.0.0.1 是同一台机器，换回 IPv4 再检查。
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !publicV6.Contains(ip) {
		return false
	}
	for _, prefix := range denied {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
