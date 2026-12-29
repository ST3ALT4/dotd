package main

import (
	"strings"
	"testing"
)

func TestParseCommand(t *testing.T) {
	cases := []struct {
		args    string
		want    string
		wantErr bool
	}{
		{args: "start", want: "start"},
		{args: "help", want: "help"},
		{args: "--help", want: "help"},
		{args: "start --help", want: "help"},
		{args: "uninstall -h", want: "help"},
		{args: "help start", want: "help"},
		{args: "status --foo", wantErr: true},
		{args: "stop --force", wantErr: true},
	}
	for _, c := range cases {
		got, err := parseCommand(strings.Fields(c.args))
		if got != c.want || (err != nil) != c.wantErr {
			t.Errorf("parseCommand(%q) = %q, %v", c.args, got, err)
		}
	}
}
