package repo_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	callPattern = regexp.MustCompile(`\.(Query|QueryRow|Exec|Prepare)\(`)
	sqlPattern  = regexp.MustCompile(`(?i)\b(SELECT|INSERT|UPDATE|DELETE|PRAGMA)\b`)
)

// The rule in AGENTS.md, enforced: a query outside internal/db/repo is a defect. internal/db owns
// the connection and the migration statements, which are schema, not data.
func TestNoSQLOutsideTheRepository(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := filepath.Join(root, "db", "db.go")
	offenders := []string{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "migrations" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if path == allowed || strings.Contains(path, filepath.Join("db", "repo")) {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(body), "\n")
		for i, line := range lines {
			if !callPattern.MatchString(line) {
				continue
			}
			window := strings.Join(lines[i:min(i+4, len(lines))], " ")
			if sqlPattern.MatchString(window) {
				offenders = append(offenders, path+":"+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Fatalf("SQL outside internal/db/repo:\n%s", strings.Join(offenders, "\n"))
	}
}
