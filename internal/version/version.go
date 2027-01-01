// Package version holds Quill's version number.
package version

import (
	"cmp"
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed version.txt
var file string

// built is set by the Makefile, from the latest release's tag.
var built string

// Current is this build's version, which `quill upgrade` compares. version.txt
// is for builds without tags, such as from a source archive.
var Current = cmp.Or(built, strings.TrimSpace(file))

// Less reports whether version a is older than b. Both look like 1.2.3.
func Less(a, b string) (bool, error) {
	x, err := parse(a)
	if err != nil {
		return false, err
	}
	y, err := parse(b)
	if err != nil {
		return false, err
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] < y[i], nil
		}
	}
	return false, nil
}

func parse(v string) (n [3]int, err error) {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return n, fmt.Errorf("invalid version %q", v)
	}
	for i, p := range parts {
		if n[i], err = strconv.Atoi(p); err != nil || n[i] < 0 {
			return n, fmt.Errorf("invalid version %q", v)
		}
	}
	return n, nil
}
