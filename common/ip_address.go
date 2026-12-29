package common

import (
	"net/netip"
	"strconv"
)

// ParseIPv4 parses "a.b.c.d" or "a.b.c.d:port" without allocating.
func ParseIPv4(ip string) (octets [4]byte, port uint16, ok bool) {
	cur, idx, inPort, hasDigit := 0, 0, false, false
	for i := 0; i < len(ip); i++ {
		c := ip[i]
		switch {
		case c >= '0' && c <= '9':
			cur = cur*10 + int(c-'0')
			hasDigit = true
		case c == '.' && !inPort && hasDigit && idx < 3 && cur <= 255:
			octets[idx] = byte(cur)
			idx++
			cur, hasDigit = 0, false
		case c == ':' && !inPort && hasDigit && idx == 3 && cur <= 255:
			octets[3] = byte(cur)
			inPort = true
			cur, hasDigit = 0, false
		default:
			return octets, 0, false
		}
	}
	if !hasDigit || idx != 3 {
		return octets, 0, false
	}
	if inPort {
		if cur > 65535 {
			return octets, 0, false
		}
		return octets, uint16(cur), true
	}
	if cur > 255 {
		return octets, 0, false
	}
	octets[3] = byte(cur)
	return octets, 0, true
}

func IPFormatToInt(ip string) (int32, uint16) {
	o, port, ok := ParseIPv4(ip)
	if !ok {
		panic(strconv.ErrSyntax)
	}
	return int32((uint32(o[0]) << 24) | (uint32(o[1]) << 16) | (uint32(o[2]) << 8) | uint32(o[3])), port
}

func IPFormatNoPortToInt(ip string) int32 {
	intIP, _ := IPFormatToInt(ip)

	return intIP
}

func IPFormatToString(ip string) (string, string) {
	intIP, intPort := IPFormatToInt(ip)

	return strconv.FormatInt(int64(intIP), 10), strconv.FormatUint(uint64(intPort), 10)
}

func IPFormatToStringLE(ip string) (string, string) {
	intIP, intPort := IPFormatToInt(ip)

	// Convert to little endian and print as big endian int
	intIP = int32((uint32(intIP) >> 24) | ((uint32(intIP) & 0x00FF0000) >> 8) | ((uint32(intIP) & 0x0000FF00) << 8) | ((uint32(intIP) & 0x000000FF) << 24))
	return strconv.FormatInt(int64(intIP), 10), strconv.FormatUint(uint64(intPort), 10)
}

func IPFormatBytes(ip string) []byte {
	intIP, _ := IPFormatToInt(ip)
	return []byte{byte(intIP >> 24), byte(intIP >> 16), byte(intIP >> 8), byte(intIP)}
}

var (
	reservedIPList = []struct {
		ip   int32
		mask int32
	}{
		{IPFormatNoPortToInt("0.0.0.0"), 8},       // RFC1122 "This host on this network"
		{IPFormatNoPortToInt("10.0.0.0"), 8},      // RFC1918 Private-Use
		{IPFormatNoPortToInt("100.64.0.0"), 10},   // RFC6598 Shared Address Space
		{IPFormatNoPortToInt("127.0.0.0"), 8},     // RFC1122 Loopback
		{IPFormatNoPortToInt("169.254.0.0"), 16},  // RFC3927 Link-Local
		{IPFormatNoPortToInt("172.16.0.0"), 12},   // RFC1918 Private-Use
		{IPFormatNoPortToInt("192.0.0.0"), 24},    // RFC6890 IETF Protocol Assignments
		{IPFormatNoPortToInt("192.0.2.0"), 24},    // RFC5737 Documentation (TEST-NET-1)
		{IPFormatNoPortToInt("192.31.196.0"), 24}, // RFC7535 AS112-v4
		{IPFormatNoPortToInt("192.52.193.0"), 24}, // RFC7450 AMT
		{IPFormatNoPortToInt("192.88.99.0"), 24},  // RFC7526 6to4 Relay Anycast
		{IPFormatNoPortToInt("192.168.0.0"), 16},  // RFC1918 Private-Use
		{IPFormatNoPortToInt("192.175.48.0"), 24}, // RFC7534 Direct Delegation AS112 Service
		{IPFormatNoPortToInt("198.18.0.0"), 15},   // RFC2544 Benchmarking
		{IPFormatNoPortToInt("198.51.100.0"), 24}, // RFC5737 Documentation (TEST-NET-2)
		{IPFormatNoPortToInt("203.0.113.0"), 24},  // RFC5737 Documentation (TEST-NET-3)
		{IPFormatNoPortToInt("224.0.0.0"), 4},     // RFC1112 Multicast
		{IPFormatNoPortToInt("240.0.0.0"), 4},     // RFC1112 Reserved for Future Use + RFC919 Limited Broadcast
	}
)

// TODO: Test this
func IsReservedIP(ip int32) bool {
	for _, reserved := range reservedIPList {
		rMask := 32 - reserved.mask
		if ip>>rMask == reserved.ip>>rMask {
			return true
		}
	}
	return false
}

func IsLocalhost(ipStr string) bool {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		addrPort, err := netip.ParseAddrPort(ipStr)
		if err != nil {
			return false
		}
		addr = addrPort.Addr()
	}
	return addr.IsLoopback()
}

func IsInternalIP(ipStr string) bool {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		addrPort, err := netip.ParseAddrPort(ipStr)
		if err != nil {
			return false
		}
		addr = addrPort.Addr()
	}
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast()
}
