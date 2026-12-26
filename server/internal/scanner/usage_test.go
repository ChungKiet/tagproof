package scanner

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

// What a run takes includes the programs it started: the browsers are most of it.
func TestUsageCountsWhatWasStarted(t *testing.T) {
	const child = `const b = Buffer.alloc(200 << 20, 1); const end = Date.now() + 2500; while (Date.now() < end) b[0]++;`
	c := &CLI{Script: script(t, `require("child_process").spawnSync(process.execPath, ["-e", `+"`"+child+"`"+`]); process.exit(2)`)}
	var got Usage
	_, err := c.Run(context.Background(), Job{OutDir: t.TempDir(), Used: func(u Usage) { got = u }})
	var cfg *ConfigError
	if !errors.As(err, &cfg) {
		t.Fatal(err)
	}
	if got.CPU < 1500*time.Millisecond || got.CPU > time.Minute {
		t.Errorf("processor time %s", got.CPU)
	}
	if (runtime.GOOS == "windows" || runtime.GOOS == "linux") && (got.Memory < 200<<20 || got.Memory > 1<<30) {
		t.Errorf("memory %d MB", got.Memory>>20)
	}
}

func TestTimeoutIsItsOwnError(t *testing.T) {
	c := &CLI{Timeout: time.Second, Script: script(t, `setInterval(() => {}, 1000)`)}
	used := false
	_, err := c.Run(context.Background(), Job{OutDir: t.TempDir(), Used: func(Usage) { used = true }})
	var late *TimeoutError
	if !errors.As(err, &late) || late.Error() != "scan timed out after 1s" || !used {
		t.Fatal(err, used)
	}
}
