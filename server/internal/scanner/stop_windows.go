package scanner

import (
	"os"
	"os/exec"
	"strconv"
)

// stop ends the process with everything it started: Windows has no signal to ask nicely.
func stop(p *os.Process) error {
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run(); err != nil {
		return p.Kill()
	}
	return nil
}
