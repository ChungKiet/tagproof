package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The server runs in a process of its own here, because the setting is for good.
func TestBrowsersCannotReadTheServersEnvironment(t *testing.T) {
	if os.Getenv("TP_NEIGHBOUR") == "1" {
		if err := closeToNeighbours(); err != nil {
			t.Fatal(err)
		}
		// A child of the same user, like the browsers.
		out, err := exec.Command("cat", fmt.Sprintf("/proc/%d/environ", os.Getpid())).CombinedOutput()
		if err == nil || strings.Contains(string(out), "SEEDSECRET") {
			t.Fatal("a child process reads the environment of the server")
		}
		return
	}
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestBrowsersCannotReadTheServersEnvironment")
	cmd.Env = append(os.Environ(), "TP_NEIGHBOUR=1", "TAGPROOF_API_TOKEN=SEEDSECRET")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
