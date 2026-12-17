package xtemp

import (
	"net"
	"strings"
)

// ResolveClientIP picks the client IP for audit records. Header values are
// parsed as a proxy chain from right to left: trusted proxy entries are
// skipped and the first untrusted IP is returned. When no valid header IP is
// available, the connection remote address is used. When every header entry
// is a trusted proxy, the leftmost header IP is returned.
func ResolveClientIP(remoteAddr string, headerValues []string, trustedProxies ...string) string {
	remoteHost := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(remoteHost); err == nil {
		remoteHost = h
	}
	remoteIP := parseIP(remoteHost)

	var ips []string
	for _, v := range headerValues {
		for _, part := range strings.Split(v, ",") {
			if ip := parseIP(strings.TrimSpace(part)); ip != "" {
				ips = append(ips, ip)
			}
		}
	}
	if len(ips) == 0 {
		if remoteIP != "" {
			return remoteIP
		}
		return remoteHost
	}
	for i := len(ips) - 1; i >= 0; i-- {
		if !isTrustedProxyIP(ips[i], trustedProxies) {
			return ips[i]
		}
	}
	return ips[0]
}

func isTrustedProxyIP(ipStr string, trustedProxies []string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	for _, entry := range trustedProxies {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(ip) {
				return true
			}
			continue
		}
		if trusted := net.ParseIP(entry); trusted != nil && trusted.Equal(ip) {
			return true
		}
	}
	return false
}

func parseIP(s string) string {
	if s == "" {
		return ""
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return ""
	}
	return ip.String()
}
