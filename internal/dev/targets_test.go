package main

import "testing"

func TestBuildTargets(t *testing.T) {
	all, err := buildTargets([]string{"all"})
	if err != nil || len(all) != len(platforms) {
		t.Fatalf("all: %d targets, %v", len(all), err)
	}
	one, err := buildTargets([]string{"windows/amd64"})
	if err != nil || one[0].out != "bin/fd-airband-windows-amd64.exe" {
		t.Fatalf("windows: %+v, %v", one, err)
	}
	for _, bad := range [][]string{{"linux/arm"}, {"-o", "x", "all"}} {
		if _, err := buildTargets(bad); err == nil {
			t.Fatalf("%v must be refused", bad)
		}
	}
}
