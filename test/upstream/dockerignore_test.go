// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package upstream

import (
	"slices"
	"strings"
	"testing"
)

// dockerignore is every line of Seerr's .dockerignore at v3.5.2, which
// keeps those paths out of upstream's image, and how the native stage
// matches it: by the text its prune deletes the path with, or, for a path
// the image keeps, by "" and the reason in kept.
var dockerignore = map[string]string{
	"**/*.md":                   "-name '*.md'",
	"**/.gitkeep":               "-name .gitkeep",
	"**/.vscode":                "-name .vscode",
	".dockerignore":             " .dockerignore ",
	".editorconfig":             " .editorconfig ",
	".eslintrc.js":              " .eslintrc.js ",
	".git":                      "",
	".gitconfig":                " .gitconfig ",
	".github":                   " .github ",
	".gitignore":                " .gitignore ",
	".pnpm-store":               " .pnpm-store ",
	".husky":                    " .husky ",
	".next":                     "",
	".prettierignore":           " .prettierignore ",
	".vscode":                   " .vscode ",
	"charts":                    " charts ",
	"config/db/*":               " config/db/* ",
	"config/logs/*":             " config/logs/* ",
	"config/*.json":             " config/*.json;",
	"cypress":                   " cypress ",
	"dist":                      "",
	"Dockerfile*":               " Dockerfile* ",
	"compose.yaml":              " compose.yaml ",
	"gen-docs":                  " gen-docs",
	"docs":                      " docs ",
	"LICENSE":                   "",
	"node_modules":              "",
	"public/os_logo_filled.png": " public/os_logo_filled.png ",
	"public/preview.jpg":        " public/preview.jpg ",
	"stylelint.config.js":       " stylelint.config.js ",
}

// kept says why the image keeps each path upstream's .dockerignore names.
var kept = map[string]string{
	".git":         "the fetch stage deletes it",
	".next":        "the build's own, which upstream's image also holds",
	"dist":         "the build's own, which upstream's image also holds",
	"node_modules": "the build's own, which upstream's image also holds",
	"LICENSE":      "Seerr's licence, which ships with its code",
}

// TestDockerignoreDropped checks the native stage drops what upstream's
// .dockerignore keeps out of its image, line for line: a line added or
// gone fails, naming it, until the prune and this list follow.
func TestDockerignoreDropped(t *testing.T) {
	t.Parallel()

	body, err := upstreamFile(t, ".dockerignore")
	if err != nil {
		t.Fatalf(".dockerignore: %v", err)
	}

	var lines []string
	for line := range strings.Lines(body) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			lines = append(lines, line)
		}
	}

	for _, line := range lines {
		if _, ok := dockerignore[line]; !ok {
			t.Errorf("Seerr's .dockerignore now keeps %s out of its image: drop it in the native stage's prune, unless Seerr reads it, and add it here", line)
		}
	}

	containerfile := read(t)
	for line, text := range dockerignore {
		switch {
		case !slices.Contains(lines, line):
			t.Errorf("Seerr's .dockerignore no longer names %s: keep it in the image if Seerr now reads it, and take it out of this list", line)
		case text == "" && kept[line] == "":
			t.Errorf("%s is kept with no reason in kept", line)
		case text != "" && !strings.Contains(containerfile, text):
			t.Errorf("the Containerfile's prune does not drop %s, which Seerr's .dockerignore names, with %q", line, text)
		}
	}
}
