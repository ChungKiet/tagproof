package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The merge itself is tested in test/unit/upgrade.test.ts. This checks the way there and back, with the real CLI.
func TestUpgradePlanCLI(t *testing.T) {
	script := filepath.Join("..", "..", "..", "dist", "cli.js")
	if _, err := os.Stat(script); err != nil {
		t.Skip("needs npm run build")
	}
	plan := "name: x\nevents:\n  - { id: ga4.page_view, destination: ga4, event: page_view } # é ✓\n"
	journeys := "base_url: https://a.example\njourneys:\n  - name: Visit\n    steps:\n      - goto: /\n"
	from := t.TempDir()
	if _, _, err := writeInputs(from, journeys+"        expect:\n          - event: ga4.page_view\n            min: 1\n", plan); err != nil {
		t.Fatal(err)
	}
	c := &CLI{Script: script}
	up, err := c.UpgradePlan(context.Background(), UpgradeJob{Journeys: journeys, Plan: plan, From: from, Base: from})
	if err != nil || len(up.Added) != 0 || len(up.Notes) != 1 || up.Journeys != journeys {
		t.Fatalf("taken out on purpose: %+v %v", up, err)
	}
	up, err = c.UpgradePlan(context.Background(), UpgradeJob{Journeys: journeys, Plan: plan, From: from})
	if err != nil || len(up.Added) != 1 || up.Plan != plan || !strings.Contains(up.Journeys, "event: ga4.page_view") {
		t.Fatalf("%+v %v", up, err)
	}
	var cfg *ConfigError
	if _, err = c.UpgradePlan(context.Background(), UpgradeJob{Journeys: "nope", Plan: plan, From: from}); !errors.As(err, &cfg) {
		t.Fatalf("invalid files: %v", err)
	}
}
