package main

import (
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"testing"
)

func TestTrustedProxyTLS(t *testing.T) {
	t.Setenv("COMICSHELF_TRUSTED_PROXIES", "")
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "http://localhost/", nil)
	c.Request.RemoteAddr = "192.0.2.10:1234"
	c.Request.Header.Set("X-Forwarded-Proto", "https")
	if secureTransport(c) {
		t.Fatal("untrusted forwarded header accepted")
	}
	t.Setenv("COMICSHELF_TRUSTED_PROXIES", "192.0.2.11")
	if secureTransport(c) {
		t.Fatal("different peer accepted")
	}
	t.Setenv("COMICSHELF_TRUSTED_PROXIES", "192.0.2.10")
	if !secureTransport(c) {
		t.Fatal("explicit TLS proxy rejected")
	}
	c.Request.Header.Set("X-Forwarded-Proto", "http")
	if secureTransport(c) {
		t.Fatal("plain proxy accepted")
	}
	t.Setenv("COMICSHELF_TRUSTED_PROXIES", "0.0.0.0/0")
	if _, err := proxyAddresses(); err == nil {
		t.Fatal("nonexact proxy accepted")
	}
}
