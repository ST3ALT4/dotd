package src

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const builtinDuplicateName = "{name} ({n}){ext}"

var (
	placeholders       = []string{"{name}", "{n}", "{date}", "{ext}"}
	placeholderPattern = regexp.MustCompile(`\{[^{}]*\}`)
)

func validateDuplicateName(template string) error {
	for _, p := range placeholderPattern.FindAllString(template, -1) {
		if !slices.Contains(placeholders, p) {
			return fmt.Errorf("unknown placeholder %s in %q (use %s)", p, template, strings.Join(placeholders, ", "))
		}
	}
	switch {
	case strings.ContainsAny(placeholderPattern.ReplaceAllString(template, ""), "{}"):
		return fmt.Errorf("unmatched brace in %q", template)
	case strings.Contains(template, "/"):
		return fmt.Errorf("%q must be a file name, without /", template)
	case !strings.Contains(template, "{n}"):
		return fmt.Errorf("%q needs {n}, so that every copy gets its own name", template)
	case !strings.HasSuffix(template, "{ext}"):
		return fmt.Errorf("%q must end with {ext}, so that the file type is kept", template)
	}
	return nil
}

func duplicateName(template, fileName string, n int, date time.Time) string {
	ext := filepath.Ext(fileName)
	return strings.NewReplacer(
		"{name}", strings.TrimSuffix(fileName, ext),
		"{n}", strconv.Itoa(n),
		"{date}", date.Format(time.DateOnly),
		"{ext}", ext,
	).Replace(template)
}

var placeholderMatchers = strings.NewReplacer(
	regexp.QuoteMeta("{name}"), `(.+)`,
	regexp.QuoteMeta("{n}"), `\d+`,
	regexp.QuoteMeta("{date}"), `\d{4}-\d{2}-\d{2}`,
	regexp.QuoteMeta("{ext}"), `(\.[^.]*)?`,
)

func originalName(template, duplicate string) (string, bool) {
	if !strings.Contains(template, "{name}") {
		return "", false
	}
	pattern := placeholderMatchers.Replace(regexp.QuoteMeta(template))
	groups := regexp.MustCompile(`(?s)\A` + pattern + `\z`).FindStringSubmatch(duplicate)
	if groups == nil {
		return "", false
	}
	name, ext := groups[1], groups[len(groups)-1]
	return name + ext, true
}

func uniquePath(dir, name, template string) string {
	dest := filepath.Join(dir, name)
	for n := 1; ; n++ {
		if _, err := os.Lstat(dest); err != nil {
			return dest
		}
		dest = filepath.Join(dir, duplicateName(template, name, n, time.Now()))
	}
}
