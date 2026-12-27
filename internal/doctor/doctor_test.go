package doctor

import (
	"errors"
	"strings"
	"testing"
)

func okDeps() Deps {
	return Deps{
		LookPath: func(string) (string, error) { return "/usr/bin/x", nil },
		ZellijVersion: func() (string, error) { return "zellij 0.46.2", nil },
		InsideZellij:  func() bool { return true },
		SettingsRead:  func() ([]byte, error) { return []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"command":"/x/swarmr hook"}]}]}}`), nil },
		StateDirProbe: func() error { return nil },
	}
}

func TestRunAllOK(t *testing.T) {
	checks := Run(okDeps())
	if !Print(checks) {
		t.Fatalf("expected all checks OK: %+v", checks)
	}
	for _, c := range checks {
		if !c.OK {
			t.Errorf("check %s failed: %+v", c.Name, c)
		}
	}
}

func TestZellijTooOld(t *testing.T) {
	d := okDeps()
	d.ZellijVersion = func() (string, error) { return "zellij 0.44.0", nil }
	checks := Run(d)
	if Print(checks) {
		t.Fatal("old zellij must fail")
	}
	for _, c := range checks {
		if c.Name == "zellij" && c.OK {
			t.Error("zellij 0.44 must not pass")
		}
	}
}

func TestZellijMissing(t *testing.T) {
	d := okDeps()
	d.ZellijVersion = func() (string, error) { return "", errors.New("not found") }
	checks := Run(d)
	for _, c := range checks {
		if c.Name == "zellij" && c.OK {
			t.Error("missing zellij must fail")
		}
	}
}

func TestZellijVersionParse(t *testing.T) {
	cases := map[string]struct {
		minor int
		ok    bool
	}{
		"zellij 0.45.1":      {45, true},
		"zellij 0.46.2":      {46, true},
		"zellij 1.2.0":       {99, true},
		"0.39.0":             {39, true},
		"garbage":            {0, false},
		"zellij 0.9":         {9, true},
	}
	for in, want := range cases {
		minor, ok := zellijMinor(in)
		if ok != want.ok || (ok && minor != want.minor) {
			t.Errorf("zellijMinor(%q) = %d, %v; want %d, %v", in, minor, ok, want.minor, want.ok)
		}
	}
}

func TestHooksMissing(t *testing.T) {
	d := okDeps()
	d.SettingsRead = func() ([]byte, error) { return nil, errors.New("no file") }
	checks := Run(d)
	for _, c := range checks {
		if c.Name == "hook config" && c.OK {
			t.Error("missing hook config must fail")
		}
	}
}

func TestHooksWithoutSwarmr(t *testing.T) {
	d := okDeps()
	d.SettingsRead = func() ([]byte, error) { return []byte(`{"other":true}`), nil }
	checks := Run(d)
	for _, c := range checks {
		if c.Name == "hook config" && c.OK {
			t.Error("settings without swarmr hook must fail")
		}
	}
}

func TestStateDirUnwritable(t *testing.T) {
	d := okDeps()
	d.StateDirProbe = func() error { return errors.New("read-only file system") }
	checks := Run(d)
	for _, c := range checks {
		if c.Name == "state dir" && c.OK {
			t.Error("unwritable state dir must fail")
		}
	}
}

func TestOutsideZellijIsInfo(t *testing.T) {
	d := okDeps()
	d.InsideZellij = func() bool { return false }
	checks := Run(d)
	for _, c := range checks {
		if c.Name == "zellij session" && strings.HasPrefix(c.Detail, "outside") && !c.OK {
			t.Error("being outside zellij is informational, not a failure")
		}
	}
}
