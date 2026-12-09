package agyauth

import (
	"strings"
	"testing"
)

func TestSanitizeCode(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "plain", in: "4/0Aabc-DEF_123", want: "4/0Aabc-DEF_123"},
		{name: "trims spaces and tabs", in: " \t4/0Aabc \t", want: "4/0Aabc"},
		{name: "inner space kept", in: "ab cd", want: "ab cd"},
		{name: "non-ascii kept", in: "códe", want: "códe"},
		{name: "exactly max length", in: strings.Repeat("a", 4096), want: strings.Repeat("a", 4096)},
		{name: "empty", in: "", wantErr: true},
		{name: "only blanks", in: " \t ", wantErr: true},
		{name: "too long", in: strings.Repeat("a", 4097), wantErr: true},
		{name: "trailing newline", in: "abc\n", wantErr: true},
		{name: "trailing CRLF", in: "abc\r\n", wantErr: true},
		{name: "inner newline", in: "ab\ncd", wantErr: true},
		{name: "inner carriage return", in: "ab\rcd", wantErr: true},
		{name: "inner tab", in: "ab\tcd", wantErr: true},
		{name: "NUL", in: "ab\x00cd", wantErr: true},
		{name: "escape", in: "ab\x1bcd", wantErr: true},
		{name: "DEL", in: "ab\x7fcd", wantErr: true},
		{name: "only a newline", in: "\n", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeCode(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SanitizeCode(%q) = %q, nil; want an error", tc.in, got)
				}
				if tc.in != "" && strings.Contains(err.Error(), tc.in) {
					t.Fatalf("error echoes the input: %q", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("SanitizeCode(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}
