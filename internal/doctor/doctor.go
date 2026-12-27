package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Check is one environment probe result.
type Check struct {
	Name   string
	OK     bool
	Detail string
	Hint   string
}

// Deps injects the environment so tests can fake it.
type Deps struct {
	LookPath      func(string) (string, error)
	ZellijVersion func() (string, error)
	InsideZellij  func() bool
	SettingsRead  func() ([]byte, error)
	StateDirProbe func() error
}

// Run executes all checks in order.
func Run(d Deps) []Check {
	if d.LookPath == nil {
		d.LookPath = defaultLookPath
	}
	if d.ZellijVersion == nil {
		d.ZellijVersion = defaultZellijVersion
	}
	if d.InsideZellij == nil {
		d.InsideZellij = func() bool { return os.Getenv("ZELLIJ_SESSION_NAME") != "" }
	}
	if d.SettingsRead == nil {
		d.SettingsRead = defaultSettingsRead
	}
	if d.StateDirProbe == nil {
		d.StateDirProbe = defaultStateDirProbe
	}

	var checks []Check
	checks = append(checks, checkZellij(d))
	checks = append(checks, checkZellijSession(d))
	checks = append(checks, checkBinary(d, "kimchi", "the day-1 agent: brew install kimchi or see https://kimchi.dev"))
	checks = append(checks, checkBinary(d, "git", "git must be on PATH"))
	checks = append(checks, checkHooks(d))
	checks = append(checks, checkStateDir(d))
	return checks
}

func checkZellij(d Deps) Check {
	ver, err := d.ZellijVersion()
	if err != nil {
		return Check{Name: "zellij", OK: false, Detail: "not found", Hint: "brew install zellij"}
	}
	minor, ok := zellijMinor(ver)
	if !ok {
		return Check{Name: "zellij", OK: true, Detail: ver + " (could not parse version)"}
	}
	if minor < 45 {
		return Check{Name: "zellij", OK: false, Detail: ver, Hint: "swarmr needs zellij >= 0.45 (list-panes --json, --session targeting)"}
	}
	return Check{Name: "zellij", OK: true, Detail: ver}
}

func checkZellijSession(d Deps) Check {
	if d.InsideZellij() {
		return Check{Name: "zellij session", OK: true, Detail: "running inside a zellij session"}
	}
	return Check{Name: "zellij session", OK: true, Detail: "outside zellij — bare `swarmr` will not open the floating pane", Hint: "run swarmr inside zellij, or use `swarmr tui`"}
}

func checkBinary(d Deps, name, hint string) Check {
	if _, err := d.LookPath(name); err != nil {
		return Check{Name: name, OK: false, Detail: "not found on PATH", Hint: hint}
	}
	return Check{Name: name, OK: true, Detail: "found on PATH"}
}

func checkHooks(d Deps) Check {
	data, err := d.SettingsRead()
	if err != nil {
		return Check{Name: "hook config", OK: false, Detail: "not installed", Hint: "run `swarmr init`, then enable Kimchi's claude-code-hook-adapter"}
	}
	if !strings.Contains(string(data), "hook") {
		return Check{Name: "hook config", OK: false, Detail: "settings exist but no swarmr hook entry", Hint: "run `swarmr init`"}
	}
	return Check{Name: "hook config", OK: true, Detail: "swarmr hook entry found"}
}

func checkStateDir(d Deps) Check {
	if err := d.StateDirProbe(); err != nil {
		return Check{Name: "state dir", OK: false, Detail: err.Error(), Hint: "check XDG_STATE_HOME and permissions"}
	}
	return Check{Name: "state dir", OK: true, Detail: "writable"}
}

// zellijMinor parses "zellij 0.45.1" into 45.
func zellijMinor(version string) (int, bool) {
	fields := strings.Fields(version)
	for _, f := range fields {
		parts := strings.SplitN(f, ".", 3)
		if len(parts) < 2 {
			continue
		}
		if parts[0] != "0" {
			// 1.x or later is fine too.
			if n, err := strconv.Atoi(parts[0]); err == nil && n >= 1 {
				return 99, true
			}
			continue
		}
		if n, err := strconv.Atoi(parts[1]); err == nil {
			return n, true
		}
	}
	return 0, false
}

func defaultLookPath(name string) (string, error) {
	return lookPath(name)
}

func defaultZellijVersion() (string, error) {
	out, err := runCapture("zellij", "--version")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func defaultSettingsRead() ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
}

func defaultStateDirProbe() error {
	root, err := stateDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	probe := filepath.Join(root, ".doctor-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return err
	}
	return os.Remove(probe)
}

// Print renders the checks and returns whether all passed.
func Print(checks []Check) bool {
	allOK := true
	for _, c := range checks {
		mark := "OK  "
		if !c.OK {
			mark = "FAIL"
			allOK = false
		}
		line := fmt.Sprintf("[%s] %-15s %s", mark, c.Name, c.Detail)
		fmt.Println(line)
		if c.Hint != "" {
			fmt.Printf("       hint: %s\n", c.Hint)
		}
	}
	return allOK
}
