package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRewriteRC(t *testing.T) {
	rc := filepath.Join(t.TempDir(), ".bashrc")
	os.WriteFile(rc, []byte("alias ll='ls -l'\nexport PATH=\"$HOME/.config/herd-lite/bin:$PATH\"\n"), 0o644)
	block := rcBegin + "\nexport PATH=\"/shims:$PATH\"\n" + rcEnd + "\n"

	// Enabling twice must not duplicate the block, and it must come last.
	for range 2 {
		if err := rewriteRC(rc, block); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile(rc)
	if strings.Count(string(got), rcBegin) != 1 || !strings.HasSuffix(string(got), block) {
		t.Fatalf("unexpected rc:\n%s", got)
	}

	if err := rewriteRC(rc, ""); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(rc)
	if strings.Contains(string(got), "laranest") || !strings.Contains(string(got), "alias ll") {
		t.Fatalf("disable should only remove our block:\n%s", got)
	}
}

func TestRewriteRCFollowsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("rc files are a Unix thing")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles-bashrc")
	if err := os.WriteFile(target, []byte("alias ll='ls -l'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(dir, ".bashrc")
	if err := os.Symlink(target, rc); err != nil {
		t.Fatal(err)
	}
	block := rcBegin + "\nexport PATH=\"/x:$PATH\"\n" + rcEnd + "\n"
	if err := rewriteRC(rc, block); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(rc); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("rc is no longer a symlink: %v", err)
	}
	got, _ := os.ReadFile(target)
	if want := "alias ll='ls -l'\n\n" + block; string(got) != want {
		t.Errorf("target = %q, want %q", got, want)
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0o600 {
		t.Errorf("mode changed to %v", info.Mode().Perm())
	}
	if err := rewriteRC(rc, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); strings.Contains(string(got), rcBegin) {
		t.Errorf("after removal = %q", got)
	}
}
