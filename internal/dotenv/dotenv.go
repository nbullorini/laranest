// Package dotenv reads and edits Laravel .env files without disturbing
// unrelated lines, comments or ordering.
package dotenv

import (
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/joho/godotenv"

	"github.com/nbullorini/laranest/internal/fsutil"
)

var lineRe = regexp.MustCompile(`^\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*=\s*(.*)$`)

// Parse reads path into a key → value map (quoting, escapes and ${VAR}
// expansion handled by godotenv).
func Parse(path string) (map[string]string, error) {
	return godotenv.Read(path)
}

// Set updates (or appends) the given keys in path, keeping everything else intact.
func Set(path string, values map[string]string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	pending := map[string]string{}
	for k, v := range values {
		pending[k] = v
	}

	for i, line := range lines {
		m := lineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if v, ok := pending[m[1]]; ok {
			lines[i] = m[1] + "=" + quote(v)
			delete(pending, m[1])
		}
	}

	keys := make([]string, 0, len(pending))
	for k := range pending {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		lines = append(lines, "")
	}
	for _, k := range keys {
		lines = append(lines, k+"="+quote(pending[k]))
	}

	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"), info.Mode().Perm())
}

// quote writes v so that both godotenv and Laravel's phpdotenv read it back
// unchanged. Single quotes are literal in both (no $VAR expansion, no
// backslash escapes); a value with a ' falls back to double quotes with
// everything those parsers treat specially escaped (godotenv still misreads
// such a value if it ends in " or \, a limitation of its parser).
func quote(v string) string {
	if v != "" && !strings.ContainsAny(v, " #\"'$\\\n\r") {
		return v
	}
	if !strings.ContainsAny(v, "'\n\r") {
		return "'" + v + "'"
	}
	r := strings.NewReplacer(`\`, `\\`, `$`, `\$`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return `"` + r.Replace(v) + `"`
}
