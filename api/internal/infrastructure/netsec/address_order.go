package netsec

import "net"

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
