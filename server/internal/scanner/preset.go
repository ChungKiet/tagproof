package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// FillIn stands in the files of a preset where the first shop had something of its own.
const FillIn = "CHANGE-ME"

// Preset is the plan of one shop as the start for another. The CLI leaves out what belongs to the first shop alone.
type Preset struct {
	Journeys string      `json:"journeys"`
	Plan     string      `json:"plan"`
	LeftOut  []string    `json:"left_out"`
	LookAt   []string    `json:"look_at"`
	Choices  PlanChoices `json:"choices"` // the rules as answers of the requirements form
}

func (c *CLI) Preset(ctx context.Context, journeys, plan, site string) (*Preset, error) {
	dir, err := os.MkdirTemp("", "tagproof-preset-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	j, p, err := writeInputs(dir, journeys, plan)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{c.Script, "preset", "-j", j, "-p", p}
	if site != "" {
		args = append(args, "--site="+site)
	}
	cmd := c.command(ctx, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		return nil, &ConfigError{Msg: tail(stderr.Bytes(), 1000, dir)}
	}
	if err != nil {
		return nil, err
	}
	var out Preset
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("preset: %w", err)
	}
	return &out, nil
}
