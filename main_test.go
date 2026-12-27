// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	// The interface does not exist, so the run fails before any network access.
	failing := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(failing, []byte(`
[[records]]
name = "host"
zone = "example.com"
type = "A"
provider = "cloudflare"
source = { kind = "interface", interface = "waymark-none" }
`), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version", []string{"--version"}, exitOK, version + "\n", ""},
		{"help", []string{"--help"}, exitOK, "", "-config"},
		{"unknown flag", []string{"--nope"}, exitUsage, "", "-nope"},
		{"extra argument", []string{"extra"}, exitUsage, "", "unexpected argument"},
		{"missing config", []string{"--config", filepath.Join(t.TempDir(), "none.toml")}, exitFailure, "", "load config"},
		{"failed record", []string{"--config", failing}, exitFailure, "", "failed=1"},
		{"failed record in a dry run", []string{"--dry-run", "--config", failing}, exitFailure, "", "failed=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(t.Context(), tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.wantCode, &stderr)
			}
			if stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
