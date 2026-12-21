package dotenv

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSetPreservesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	orig := "# App\nAPP_NAME=\"My App\"\nAPP_URL=http://localhost\n\nexport DB_HOST=127.0.0.1 # local\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Set(path, map[string]string{"APP_URL": "http://demo.localhost", "DB_HOST": "db", "NEW_KEY": "a b"}); err != nil {
		t.Fatal(err)
	}

	got, _ := os.ReadFile(path)
	want := "# App\nAPP_NAME=\"My App\"\nAPP_URL=http://demo.localhost\n\nDB_HOST=db\n\nNEW_KEY='a b'\n"
	if string(got) != want {
		t.Errorf("unexpected file:\n%s\nwant:\n%s", got, want)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("permissions changed to %v", info.Mode().Perm())
	}

	vars, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	if vars["APP_NAME"] != "My App" || vars["NEW_KEY"] != "a b" || vars["DB_HOST"] != "db" {
		t.Errorf("round trip failed: %v", vars)
	}
}

func TestSetRoundTrip(t *testing.T) {
	values := []string{"p@ss$HOME", `C:\a\b`, "it's", "a b#c", "", `it's $HOME\x "q" end`, "line1\nline2", "plain", "base64:abc=="}
	for _, v := range values {
		path := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(path, []byte("HOME=/root\nKEY=old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Set(path, map[string]string{"KEY": v}); err != nil {
			t.Fatal(err)
		}
		vars, err := Parse(path)
		if err != nil {
			t.Fatal(err)
		}
		if vars["KEY"] != v {
			raw, _ := os.ReadFile(path)
			t.Errorf("Set(%q) read back as %q; file:\n%s", v, vars["KEY"], raw)
		}
	}
}
