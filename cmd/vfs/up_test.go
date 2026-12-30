package main

import (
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
