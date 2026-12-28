package api_test

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A script that closes the connection after each call, and whose body arrives after the headers, must get its answer:
// one that is lost looks like a failed call, and the script sends it again.
func TestAnswerReachesClientThatCloses(t *testing.T) {
	e := newEnv(t)
	id := int64(e.create()["id"].(float64))
	late := func(path, tok, body string, sent int) (int, error) {
		c, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", path, tok, len(body))
		time.Sleep(50 * time.Millisecond)
		if _, err := c.Write([]byte(body[:sent])); err != nil {
			return 0, err
		}
		if sent < len(body) {
			_ = c.(*net.TCPConn).CloseWrite()
		}
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	second := strings.Replace(projectJSON, "Demo shop", "Second shop", 1)
	recon := fmt.Sprintf("/api/projects/%d/recon/runs", id)
	for name, c := range map[string]struct {
		path, tok, body string
		sent, want      int
	}{
		"a call that needs no body":  {recon, token, "{}", 2, 202},
		"a call that reads its body": {"/api/projects", token, second, len(second), 201},
		"a wrong token":              {recon, "wrong", "{}", 2, 401},
		"a body that ends early":     {recon, token, "{}", 1, 400},
	} {
		if got, err := late(c.path, c.tok, c.body, c.sent); err != nil || got != c.want {
			t.Errorf("%s: %d %v, want %d", name, got, err, c.want)
		}
	}
}
