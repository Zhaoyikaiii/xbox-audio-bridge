package transport

import (
	"net/http"
	"testing"
)

func TestProxy(t *testing.T) {
	c, err := Client("http://127.0.0.1:9999")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "https://example.test", nil)
	u, err := c.Transport.(*http.Transport).Proxy(req)
	if err != nil || u.Host != "127.0.0.1:9999" {
		t.Fatal(err)
	}
	if _, err = Client("127.0.0.1:8080"); err == nil {
		t.Fatal("accepted missing scheme")
	}
}
