// SPDX-License-Identifier: GPL-3.0-only

package credential

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	name     = "example-api-token"
	variable = "EXAMPLE_API_TOKEN"
)

func TestGet(t *testing.T) {
	text := func(s string) *string { return &s }
	tests := []struct {
		name      string
		file, env *string
		want      string
		wantErr   string
	}{
		{name: "file wins", file: text("from-file\n"), env: text("from-env"), want: "from-file"},
		{name: "environment is the fallback", env: text("from-env"), want: "from-env"},
		{name: "neither", wantErr: "no systemd credential"},
		{name: "empty file does not fall back", file: text("\n"), env: text("from-env"), wantErr: "is empty"},
		{name: "empty variable", env: text(""), wantErr: "is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CREDENTIALS_DIRECTORY", dir)
			if tt.file != nil {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(*tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.env != nil {
				t.Setenv(variable, *tt.env)
			}
			got, err := Get(name)
			if got != tt.want {
				t.Errorf("Get = %q, want %q", got, tt.want)
			}
			if (err != nil) != (tt.wantErr != "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestGetReportsUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	t.Setenv(variable, "from-env")
	if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Get(name); err == nil {
		t.Errorf("Get = %q, want an error instead of the fallback", got)
	}
}
