package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every TD_ setting the program reads is explained in docs/settings.md, and
// nothing is explained there that it does not read.
func TestSettingsAreDocumented(t *testing.T) {
	doc, err := os.ReadFile("../../docs/settings.md")
	if err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, m := range regexp.MustCompile("`(TD_[A-Z0-9_]+)`").FindAllStringSubmatch(string(doc), -1) {
		documented[m[1]] = true
	}
	literal, read := regexp.MustCompile(`"(TD_[A-Z0-9_]+)"`), map[string]bool{}
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
				strings.HasSuffix(path, "web/clientscripts.go") { // variables of scripts, not settings
				return err
			}
			b, err := os.ReadFile(path)
			for _, m := range literal.FindAllStringSubmatch(string(b), -1) {
				read[m[1]] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for name := range read {
		if !documented[name] {
			t.Errorf("%s is not in docs/settings.md", name)
		}
	}
	for name := range documented {
		if !read[name] {
			t.Errorf("%s is in docs/settings.md, but nothing reads it", name)
		}
	}
}
