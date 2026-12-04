package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestDevOrigins(t *testing.T) {
	t.Run("SA-015 dev origins are loopback only", testDevOrigins)
}

func testDevOrigins(t *testing.T) {
	for _, bad := range []string{"https://evil.example.com", "http://192.168.1.5:5173", "http://127.0.0.1:5173/app", "127.0.0.1:5173", "null", "chrome-extension://x"} {
		if _, err := New(Config{DataDir: t.TempDir(), DevOrigins: []string{bad}}); err == nil {
			t.Errorf("New accepted dev origin %q", bad)
		}
	}
	_, hs, _ := start(t, Config{DevOrigins: []string{"http://127.0.0.1:5173", "http://localhost:5173/"}})
	call := func(origin string) *http.Response {
		req, _ := http.NewRequest("POST", hs.URL+"/san.acceptance.v1.ProjectService/ListProjects", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	for _, o := range []string{"http://127.0.0.1:5173", "http://localhost:5173"} {
		if res := call(o); res.StatusCode != 200 || res.Header.Get("Access-Control-Allow-Origin") != o {
			t.Errorf("dev origin %q: status %d, ACAO %q", o, res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
		}
	}
	for _, o := range []string{"http://127.0.0.1:5174", "https://evil.example.com", "http://localhost:5173/"} {
		if res := call(o); res.StatusCode != 403 || res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("origin %q: status %d, ACAO %q", o, res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
		}
	}
}
