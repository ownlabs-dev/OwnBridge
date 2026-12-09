package main

import (
	"net"
	"net/http"
	"strings"
	"testing"
)

// Long request headers are refused before any handler runs (Go's default
// would read 1 MB of them).
func TestHTTPServerHeaderLimit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPServer("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	get := func(header string) int {
		t.Helper()
		req, _ := http.NewRequest("GET", "http://"+ln.Addr().String()+"/", nil)
		req.Header.Set("X-Long", header)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(strings.Repeat("a", 32<<10)); code != http.StatusOK {
		t.Fatalf("32 KB header: %d", code)
	}
	if code := get(strings.Repeat("a", 200<<10)); code != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("200 KB header: %d", code)
	}
}
