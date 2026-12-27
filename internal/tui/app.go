package tui

import (
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/fsnotify/fsnotify"

	"swarmr/internal/config"
	"swarmr/internal/manifest"
	"swarmr/internal/session"
	"swarmr/internal/zellij"
)

type strErr string

func (e strErr) Error() string { return string(e) }

// waitForActivity coalesces fsnotify events and a 1s ticker into
// activityMsg. The ticker guarantees liveness checks even when no hook
// writes anything (dead panes, closed sessions).
func waitForActivity(d deps) tea.Cmd {
	ch := activityChan(d)
	return func() tea.Msg {
		<-ch
		return activityMsg{}
	}
}

// activityChan returns the shared activity channel for the deps,
// starting the watcher goroutine once. The channel carries fsnotify
// events and a 1-second ticker; both trigger a reconcile.
func activityChan(d deps) <-chan struct{} {
	ch := make(chan struct{}, 1)
	send := func() {
		select {
		case ch <- struct{}{}:
		default:
			// An event is already pending; coalesce.
		}
	}

	// Ticker: guarantees liveness checks without hook traffic.
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for range t.C {
			send()
		}
	}()

	// fsnotify: instant status updates when hooks write manifests.
	go func() {
		watcher, err := fsnotify.NewWatcher()
		if err != nil {
			return // ticker still works
		}
		defer watcher.Close()
		// Watch the state tree; new project dirs appear over time, so
		// re-walk on every create event.
		var addDir func(root string)
		addDir = func(root string) {
			_ = watcher.Add(root)
			entries, err := osReadDir(root)
			if err != nil {
				return
			}
			for _, e := range entries {
				if e.IsDir() {
					addDir(root + "/" + e.Name())
				}
			}
		}
		addDir(stateRoot(d.store))
		for {
			select {
			case ev, ok := <-watcher.Events:
				if !ok {
					return
				}
				if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) != 0 {
					if d := dirOf(ev.Name); d != "" {
						addDir(d)
					}
					send()
				}
			case <-watcher.Errors:
				return
			}
		}
	}()

	return ch
}

func stateRoot(store *manifest.Store) string {
	root, _ := manifest.StateDir()
	return root
}

func osReadDir(root string) ([]os.DirEntry, error) {
	return os.ReadDir(root)
}

func dirOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[:i]
		}
	}
	return ""
}

// Run starts the dashboard. It blocks until the user quits.
func Run(store *manifest.Store, driver zellij.Driver, mgr *session.Manager, cfg config.Config, projectRoot string) error {
	m := New(store, driver, mgr, cfg, projectRoot)
	p := tea.NewProgram(m)
	_, err := p.Run()
	return err
}
