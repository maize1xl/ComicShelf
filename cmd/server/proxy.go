package main

import (
	"errors"
	"net"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// Only exact operator-configured proxy IPs can attest that TLS was terminated.
// Forwarded headers from any other peer do not authorize token transport.
func proxyAddresses() ([]string, error) {
	raw := strings.TrimSpace(os.Getenv("COMICSHELF_TRUSTED_PROXIES"))
	if raw == "" {
		return nil, nil
	}
	addresses := strings.Split(raw, ",")
	for i, entry := range addresses {
		entry = strings.TrimSpace(entry)
		ip := net.ParseIP(entry)
		if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
			return nil, errors.New("COMICSHELF_TRUSTED_PROXIES requires exact proxy IP addresses")
		}
		addresses[i] = ip.String()
	}
	return addresses, nil
}
func secureTransport(c *gin.Context) bool {
	if c.Request.TLS != nil {
		return true
	}
	if c.GetHeader("X-Forwarded-Proto") != "https" {
		return false
	}
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		return false
	}
	peer := net.ParseIP(host)
	addresses, err := proxyAddresses()
	if err != nil {
		return false
	}
	for _, address := range addresses {
		if peer.Equal(net.ParseIP(address)) {
			return true
		}
	}
	return false
}
