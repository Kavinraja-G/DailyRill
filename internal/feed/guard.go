package feed

import (
	"net/netip"
	"syscall"
)

var blockedPrefixes = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"224.0.0.0/4", "240.0.0.0/4",
		// ::/96 covers ::, ::1 and the deprecated IPv4-compatible form.
		"::/96", "64:ff9b:1::/48", "100::/64", "2001::/32", "fc00::/7", "fe80::/10", "fec0::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var (
	nat64  = netip.MustParsePrefix("64:ff9b::/96")
	sixTo4 = netip.MustParsePrefix("2002::/16")
)

func blocked(ip netip.Addr, allow []netip.Prefix) bool {
	ip = ip.Unmap().WithZone("")
	for _, p := range allow {
		if p.Contains(ip) {
			return false
		}
	}
	// NAT64 and 6to4 reach the IPv4 address embedded in them.
	b := ip.As16()
	if nat64.Contains(ip) {
		return blocked(netip.AddrFrom4([4]byte(b[12:])), allow)
	}
	if sixTo4.Contains(ip) {
		return blocked(netip.AddrFrom4([4]byte(b[2:6])), allow)
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// dialControl sees the resolved address of every connection, so DNS rebinding
// and redirects cannot get around it.
func dialControl(allow []netip.Prefix) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || blocked(ap.Addr(), allow) {
			return ErrBlockedAddress
		}
		return nil
	}
}
