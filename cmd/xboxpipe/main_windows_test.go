package main

import (
	"errors"
	"flag"
	"testing"
)

func TestCommandOptions(t *testing.T) {
	for _, name := range []string{"login", "setup", "consoles", "devices", "run", "tray"} {
		if err := execute(t.Context(), []string{name, "--help"}); !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"run", "tray"} {
		for _, bad := range []string{"--volume=NaN", "--volume=2.5", "--volume=-1", "--buffer-ms=5", "--buffer-ms=300", "extra"} {
			if err := execute(t.Context(), []string{name, bad}); err == nil {
				t.Fatal(name, bad)
			}
		}
	}
}
