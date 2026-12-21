//go:build linux

package systemd

import "testing"

func TestUnitQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/home/me/.local/bin/laranest": `"/home/me/.local/bin/laranest"`,
		"/home/my user/bin/laranest":   `"/home/my user/bin/laranest"`,
		`/opt/a"b\c/laranest`:          `"/opt/a\"b\\c/laranest"`,
		"/opt/100%/laranest":           `"/opt/100%%/laranest"`,
	} {
		if got := unitQuote(in); got != want {
			t.Errorf("unitQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
