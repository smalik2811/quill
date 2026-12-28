package main

import (
	"strings"
	"testing"
)

func TestCheckCanRun(t *testing.T) {
	if err := checkCanRun("quill", false, true); err != nil {
		t.Error(err)
	}
	if err := checkCanRun("./quill", true, false); err == nil || !strings.Contains(err.Error(), "sudo ./quill stop\n") {
		t.Errorf("service running: %v", err)
	}
	if err := checkCanRun("./quill", false, false); err == nil || !strings.HasSuffix(err.Error(), "run: sudo ./quill run") {
		t.Errorf("no access: %v", err)
	}
}
