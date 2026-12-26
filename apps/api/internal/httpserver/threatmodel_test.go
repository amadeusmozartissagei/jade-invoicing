package httpserver

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ADR 0027, criterion 7: a control in the threat model names the test that
// proves it. A test that is renamed or deleted must not leave a claim behind.
func TestThreatModelNamesRealTests(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	doc, err := os.ReadFile(filepath.Join(root, "docs", "security", "threat-model.md"))
	if err != nil {
		t.Fatal(err)
	}
	var tests strings.Builder
	for _, dir := range []string{"apps/api/internal", "apps/demo/e2e", "apps/demo/lib"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, "_test.go") && !strings.HasSuffix(path, ".test.ts") && !strings.HasSuffix(path, ".spec.ts") {
				return err
			}
			b, err := os.ReadFile(path) //nolint:gosec // G304: files of this repository
			tests.Write(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// Go tests by name; tests of the demo as "the title".
	names := regexp.MustCompile("`(Test\\w+)`|`(\"[^`]+\")`").FindAllStringSubmatch(string(doc), -1)
	if len(names) < 20 {
		t.Fatalf("found only %d names of tests", len(names))
	}
	for _, n := range names {
		want := "test(" + n[2] + ","
		if n[1] != "" {
			want = "func " + n[1] + "("
		}
		if !strings.Contains(tests.String(), want) {
			t.Errorf("the threat model names %s%s, which does not exist", n[1], n[2])
		}
	}
}
