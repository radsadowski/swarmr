package zellij

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	keybindMarkerBegin = "// swarmr-managed keybind BEGIN"
	keybindMarkerEnd   = "// swarmr-managed keybind END"
)

// altMBindRE finds a plain Alt m binding in a comment-free KDL config.
var altMBindRE = regexp.MustCompile(`(?i)\bbind\b[^\n{]*"alt m"`)

// KeybindConfigPath returns the zellij config file path, using the same
// environment overrides as zellij itself.
func KeybindConfigPath() (string, error) {
	if p := os.Getenv("ZELLIJ_CONFIG_FILE"); p != "" {
		return p, nil
	}
	dir := os.Getenv("ZELLIJ_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config", "zellij")
	}
	return filepath.Join(dir, "config.kdl"), nil
}

// MergeKeybindConfig registers the Alt m dashboard keybind in the zellij
// config at path. The keybind sits in a marker-delimited block so a
// second run replaces that block instead of adding another binding. A
// missing config file is created with only the keybinds block, which
// keeps zellij's default bindings.
func MergeKeybindConfig(path, binPath string) (bool, error) {
	old, err := os.ReadFile(path)
	existed := err == nil
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	src := string(old)
	block := keybindBlock(binPath)

	if begin, end, ok := managedRange(src); ok {
		out := src[:begin] + block + "\n" + src[end:]
		if out == src {
			return false, nil
		}
		return true, writeConfig(path, []byte(out), existed)
	}

	if altMBindRE.MatchString(stripComments(src)) {
		return false, fmt.Errorf("zellij config %s already binds Alt m outside the swarmr block; remove that binding and run `swarmr init` again", path)
	}

	if !existed || strings.TrimSpace(src) == "" {
		out := "keybinds {\n" + block + "\n}\n"
		return true, writeConfig(path, []byte(out), existed)
	}

	_, closeBrace, ok := findKeybindsBlock(src)
	var out string
	if !ok {
		out = src
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "\nkeybinds {\n" + block + "\n}\n"
	} else {
		out = insertIntoKeybinds(src, closeBrace, block)
	}
	return true, writeConfig(path, []byte(out), true)
}

func keybindBlock(binPath string) string {
	return strings.Join([]string{
		"    " + keybindMarkerBegin,
		"    // Do not edit manually; run `swarmr init` to update.",
		`    shared_except "locked" {`,
		`        bind "Alt m" "Alt M" {`,
		fmt.Sprintf(`            Run %s "tui" {`, kdlQuote(binPath)),
		"                floating true",
		"                close_on_exit true",
		`                name "swarmr"`,
		"            }",
		"        }",
		"    }",
		"    " + keybindMarkerEnd,
	}, "\n")
}

func kdlQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// managedRange returns the byte range of the swarmr block, including the
// indentation before the begin marker and the trailing newline.
func managedRange(src string) (int, int, bool) {
	b := strings.Index(src, keybindMarkerBegin)
	if b < 0 {
		return 0, 0, false
	}
	lineStart := strings.LastIndexByte(src[:b], '\n') + 1
	e := strings.Index(src[b:], keybindMarkerEnd)
	if e < 0 {
		return 0, 0, false
	}
	end := b + e + len(keybindMarkerEnd)
	lineEnd := end
	if nl := strings.IndexByte(src[end:], '\n'); nl >= 0 {
		lineEnd = end + nl + 1
	} else {
		lineEnd = len(src)
	}
	return lineStart, lineEnd, true
}

// insertIntoKeybinds puts block before the closing brace of the keybinds
// block. The block already ends without a trailing newline.
func insertIntoKeybinds(src string, closeBrace int, block string) string {
	lineStart := strings.LastIndexByte(src[:closeBrace], '\n') + 1
	if strings.TrimSpace(src[lineStart:closeBrace]) == "" {
		return src[:lineStart] + block + "\n" + src[lineStart:]
	}
	return src[:closeBrace] + "\n" + block + "\n" + src[closeBrace:]
}

func writeConfig(path string, data []byte, existed bool) error {
	if existed {
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path+".bak", old, 0o600); err != nil {
			return err
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// findKeybindsBlock returns the offsets of the opening and closing braces
// of the top-level keybinds block.
func findKeybindsBlock(src string) (int, int, bool) {
	i := 0
	depth := 0
	sawKeybinds := false
	for i < len(src) {
		i = skipSpaceAndComments(src, i)
		if i >= len(src) {
			break
		}
		c := src[i]
		switch {
		case c == '"':
			i = skipString(src, i)
		case isRawStringStart(src, i):
			i = skipString(src, i)
		case c == '{':
			if depth == 0 && sawKeybinds {
				closeBrace, ok := matchBrace(src, i)
				if !ok {
					return 0, 0, false
				}
				return i, closeBrace, true
			}
			depth++
			sawKeybinds = false
			i++
		case c == '}':
			if depth > 0 {
				depth--
			}
			sawKeybinds = false
			i++
		case c == ';' || c == '=':
			i++
		default:
			tok, next := readToken(src, i)
			if depth == 0 && tok == "keybinds" {
				sawKeybinds = true
			}
			if next == i {
				i++
			} else {
				i = next
			}
		}
	}
	return 0, 0, false
}

func matchBrace(src string, open int) (int, bool) {
	depth := 0
	i := open
	for i < len(src) {
		i = skipSpaceAndComments(src, i)
		if i >= len(src) {
			break
		}
		switch {
		case src[i] == '"':
			i = skipString(src, i)
		case isRawStringStart(src, i):
			i = skipString(src, i)
		case src[i] == '{':
			depth++
			i++
		case src[i] == '}':
			depth--
			if depth == 0 {
				return i, true
			}
			i++
		default:
			i++
		}
	}
	return 0, false
}

func skipSpaceAndComments(src string, i int) int {
	for i < len(src) {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if c == '/' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '-') {
			if nl := strings.IndexByte(src[i:], '\n'); nl >= 0 {
				i += nl + 1
			} else {
				return len(src)
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			if end := strings.Index(src[i+2:], "*/"); end >= 0 {
				i += 2 + end + 2
				continue
			}
			return len(src)
		}
		return i
	}
	return i
}

func isRawStringStart(src string, i int) bool {
	if i >= len(src) || src[i] != 'r' {
		return false
	}
	j := i + 1
	for j < len(src) && src[j] == '#' {
		j++
	}
	return j < len(src) && src[j] == '"'
}

func skipString(src string, i int) int {
	if isRawStringStart(src, i) {
		j := i + 1
		hashes := 0
		for j < len(src) && src[j] == '#' {
			hashes++
			j++
		}
		closeTok := `"` + strings.Repeat("#", hashes)
		if k := strings.Index(src[j+1:], closeTok); k >= 0 {
			return j + 1 + k + len(closeTok)
		}
		return len(src)
	}
	j := i + 1
	for j < len(src) {
		switch src[j] {
		case '\\':
			j += 2
		case '"':
			return j + 1
		default:
			j++
		}
	}
	return len(src)
}

func readToken(src string, i int) (string, int) {
	j := i
	for j < len(src) {
		c := src[j]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' ||
			c == '{' || c == '}' || c == '(' || c == ')' ||
			c == ';' || c == '=' || c == '"' {
			break
		}
		j++
	}
	return src[i:j], j
}

// stripComments removes KDL line and block comments while keeping
// strings intact, so binding detection ignores commented-out lines.
func stripComments(src string) string {
	var b strings.Builder
	i := 0
	for i < len(src) {
		c := src[i]
		if c == '"' || isRawStringStart(src, i) {
			j := skipString(src, i)
			b.WriteString(src[i:j])
			i = j
			continue
		}
		if c == '/' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '-') {
			if nl := strings.IndexByte(src[i:], '\n'); nl >= 0 {
				i += nl
			} else {
				break
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			if end := strings.Index(src[i+2:], "*/"); end >= 0 {
				b.WriteByte(' ')
				i += 2 + end + 2
				continue
			}
			break
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}
