package httpx

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every outbound request comes from the client this package builds, so the proxy setting reaches
// all of them and the environment's proxy variables cannot take one path unproxied.
func TestEveryClientIsBuiltInHttpx(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := filepath.Join(root, "internal", "httpx", "httpx.go")
	needles := []string{
		"&http.Client{", "http.Client{", "http.DefaultClient", "http.DefaultTransport",
		"http.Get(", "http.Post(", "http.Head(", "ProxyFromEnvironment",
	}
	offenders := []string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "Temp", "web", "node_modules", "testdata":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if path == allowed {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(body), "\n") {
			for _, needle := range needles {
				if strings.Contains(line, needle) {
					offenders = append(offenders, path+":"+strconv.Itoa(i+1)+" "+strings.TrimSpace(line))
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(offenders) > 0 {
		t.Fatalf("a client or a default transport outside internal/httpx:\n%s", strings.Join(offenders, "\n"))
	}
}
