package scanner

import (
	"fmt"
	"os/exec"
	"time"
)

// Usage is what a run took from the machine, with every browser it started.
type Usage struct {
	CPU time.Duration // of all processor cores together
	// Memory is the most it held at one time, in bytes; 0: not known on this system.
	Memory int64
}

// TimeoutError means that a run was ended because it took too long.
type TimeoutError struct {
	What  string
	After time.Duration
}

func (e *TimeoutError) Error() string { return fmt.Sprintf("%s timed out after %s", e.What, e.After) }

// run is cmd.Run with an eye on what it uses.
func run(cmd *exec.Cmd, used func(Usage)) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	stop := watch(cmd.Process.Pid)
	err := cmd.Wait()
	u := stop()
	if s := cmd.ProcessState; s != nil {
		u.CPU = max(u.CPU, s.UserTime()+s.SystemTime())
	}
	if used != nil {
		used(u)
	}
	return err
}
