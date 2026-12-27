// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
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
		{"never reports success without updating", []string{"--config", "config.example.toml"}, exitFailure, "", errNotImplemented.Error()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.wantCode {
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
