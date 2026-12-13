package netsec

import "net"

// PreferIPv4 keeps DNS pinning usable on networks advertising an IPv6 route
// whose upstream connectivity is broken. IPv6-only hosts remain supported.
// Callers must validate ALL resolved addresses before choosing a destination.
// The resolver's slice is never mutated (it may be shared or cached).
func PreferIPv4(addresses []string) []string {
	ordered := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if net.ParseIP(address).To4() != nil {
			ordered = append(ordered, address)
		}
	}
	for _, address := range addresses {
		if net.ParseIP(address).To4() == nil {
			ordered = append(ordered, address)
		}
	}
	return ordered
}
