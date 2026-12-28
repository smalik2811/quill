package main

import "testing"

func TestParseSpeed(t *testing.T) {
	for _, arg := range []string{"120", "120%"} {
		if got, err := parseSpeed(arg); err != nil || got != 120 {
			t.Errorf("parseSpeed(%q) = %d, %v", arg, got, err)
		}
	}
	for _, arg := range []string{"", "fast", "1.2", "%"} {
		if _, err := parseSpeed(arg); err == nil {
			t.Errorf("parseSpeed(%q) should fail", arg)
		}
	}
}
