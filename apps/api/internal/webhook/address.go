package webhook

import (
	"errors"
	"net/netip"
	"net/url"
)

// errAddress is what a connection to a refused address fails with.
var errAddress = errors.New("address not allowed")

// Refused addresses (ADR 0022, V8), from the IANA special-purpose registries.
//
// IPv4: every block that is not globally reachable, the retired 6to4 relays,
// and multicast.
//
// IPv6: only 2000::/3 is assigned for global use, so everything outside it is
// refused (loopback, fc00::/7, fe80::/10, NAT64), and so are the special
// blocks inside it.
var (
	refused4 = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4")
	global6  = netip.MustParsePrefix("2000::/3")
	refused6 = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(list))
	for _, s := range list {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// checkAddress refuses an address that does not belong to the public
// internet.
func checkAddress(ip netip.Addr) error {
	ip = ip.Unmap() // ::ffff:127.0.0.1 is 127.0.0.1
	refused := refused4
	if !ip.Is4() {
		refused = refused6
		// Contains is false for an address with a zone and for no address.
		if !global6.Contains(ip) {
			return errAddress
		}
	}
	for _, p := range refused {
		if p.Contains(ip) {
			return errAddress
		}
	}
	return nil
}

// CheckURL says what is wrong with a URL as a webhook endpoint, or returns
// an empty string. A host name is not looked up: only the address at the
// moment of a connection counts, and the Sender checks that one.
func CheckURL(s string) string {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Scheme != "https" || u.Hostname() == "":
		return "url must be an https:// URL"
	case u.Port() != "" && u.Port() != "443":
		return "url must use port 443"
	case u.User != nil:
		return "url must not contain a user name or password"
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && checkAddress(ip) != nil {
		return "url must not point to a private or reserved address"
	}
	return ""
}
