// SPDX-License-Identifier: GPL-3.0-only

// Package credential reads secrets from systemd credentials or, failing that,
// from environment variables. Its errors never contain a secret.
package credential

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Lookup returns the secret with the given name.
type Lookup func(name string) (string, error)

// Get reads the file called name in $CREDENTIALS_DIRECTORY, which systemd sets
// for ImportCredential=. Without that file it reads the environment variable with
// the same name in upper case: "cloudflare-api-token" becomes
// CLOUDFLARE_API_TOKEN.
func Get(name string) (string, error) {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err == nil {
			return nonEmpty(string(content), "credential "+name)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("read credential: %w", err)
		}
	}
	variable := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
	value, ok := os.LookupEnv(variable)
	if !ok {
		return "", fmt.Errorf("no systemd credential %s and no environment variable %s", name, variable)
	}
	return nonEmpty(value, "environment variable "+variable)
}

func nonEmpty(value, origin string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is empty", origin)
	}
	return value, nil
}
