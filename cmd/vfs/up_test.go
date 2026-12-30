package main

import (
	"os/exec"
	"reflect"
	"testing"
)

func TestDetachedArgs(t *testing.T) {
	defer func(old bool) { noIndex = old }(noIndex)

	want := []string{"serve", "--mcp", ":9090", "--dashboard-port", "4000"}
	noIndex = false
	if got := detachedArgs(":9090", "4000"); !reflect.DeepEqual(got, want) {
		t.Errorf("detachedArgs = %q, want %q", got, want)
	}
	noIndex = true
	if got := detachedArgs(":9090", "4000"); !reflect.DeepEqual(got, append(want, "--no-index")) {
		t.Errorf("detachedArgs with --no-index = %q", got)
	}
}

func TestStayedUp(t *testing.T) {
	for seconds, want := range map[string]bool{"0": false, "30": true} {
		child := exec.Command("sleep", seconds)
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		got := stayedUp(child)
		_ = child.Process.Kill()
		if got != want {
			t.Errorf("stayedUp(sleep %s) = %v, want %v", seconds, got, want)
		}
	}
}
