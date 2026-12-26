package main

import (
	"strings"
	"testing"
)

func TestAutostartUnit(t *testing.T) {
	got := autostartUnit("/home/me/my bin/litecode", []string{"-db=/tmp/100%.db"}, `/a:/b"c`)
	for _, want := range []string{
		`ExecStart="/home/me/my bin/litecode" "-db=/tmp/100%%.db"`,
		`Environment="PATH=/a:/b\"c"`,
		"Restart=on-failure",
		"WantedBy=default.target",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("unit missing %q:\n%s", want, got)
		}
	}
}
