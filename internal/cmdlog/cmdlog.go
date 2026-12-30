// Package cmdlog records the commands that swarmr runs. The dashboard
// shows the record in a console panel.
//
// The recorder lives in its own package so that the packages that run
// commands can record them without importing the dashboard. The
// recorder imports no other swarmr package.
package cmdlog

import (
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// defaultCapacity is how many entries the global recorder keeps.
const defaultCapacity = 1000

// maxOutput is the byte limit for the recorded output of one command.
// The `zellij dump-screen` command returns a whole screen.
const maxOutput = 500

// Entry is one recorded command.
type Entry struct {
	// At is the time the command started.
	At time.Time
	// Dir is the working directory of the command. It is empty when the
	// command runs in the dashboard process directory.
	Dir string
	// Argv is the command line, including the program name.
	Argv []string
	// ExitCode is the exit status. It is -1 when the command failed
	// without an exit status.
	ExitCode int
	// Err is the error message of a failed command.
	Err string
	// Output is the captured output of the command.
	Output string
	// Duration is how long the command ran.
	Duration time.Duration
	// Running is true while the command runs.
	Running bool
	// Quiet is true for a read-only command. The dashboard polls these
	// commands every second.
	Quiet bool

	// seq identifies the entry while the command runs. The result
	// function finds its entry with this number.
	seq uint64
}

// Command renders the command line of the entry.
func (e Entry) Command() string {
	return strings.Join(e.Argv, " ")
}

// Result is the outcome of one command.
type Result struct {
	// ExitCode is the exit status of the command.
	ExitCode int
	// Err is the error message of a failed command.
	Err string
	// Output is the captured output of the command.
	Output string
}

// ResultFrom builds a Result from the error and the captured output of
// a command. The standard error is used as the output when the standard
// output is empty. The output is cut at maxOutput bytes.
func ResultFrom(err error, stdout, stderr string) Result {
	res := Result{ExitCode: 0}
	out := stdout
	if strings.TrimSpace(out) == "" {
		out = stderr
	}
	res.Output = cut(out, maxOutput)
	if err == nil {
		return res
	}
	res.ExitCode = -1
	res.Err = err.Error()
	var exitErr *exec.ExitError
	if asExitError(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		if strings.TrimSpace(res.Output) == "" {
			res.Output = cut(string(exitErr.Stderr), maxOutput)
		}
	}
	return res
}

// asExitError reports whether err is an *exec.ExitError.
func asExitError(err error, target **exec.ExitError) bool {
	for err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// cut shortens a string to n bytes.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Recorder collects the entries of the commands that ran. It is safe
// for concurrent use.
type Recorder struct {
	mu      sync.Mutex
	entries []Entry
	seq     uint64
	cap     int
}

// New returns a recorder that keeps the newest cap entries.
func New(cap int) *Recorder {
	if cap <= 0 {
		cap = defaultCapacity
	}
	return &Recorder{cap: cap}
}

// Begin records the start of a command. It returns the function that
// records the result. The caller must call that function after the
// command finishes, also when the command fails.
//
// The recorder does not capture the output. The caller owns the output
// buffers and passes the captured values to ResultFrom.
func (r *Recorder) Begin(cmd *exec.Cmd, dir string) func(Result) {
	if r == nil {
		return func(Result) {}
	}
	argv := []string{}
	if cmd != nil {
		argv = append(argv, cmd.Args...)
	}
	r.mu.Lock()
	r.seq++
	seq := r.seq
	r.entries = append(r.entries, Entry{
		At:       time.Now(),
		Dir:      dir,
		Argv:     argv,
		ExitCode: -1,
		Running:  true,
		Quiet:    Quiet(argv),
		seq:      seq,
	})
	r.trimLocked()
	r.mu.Unlock()

	return func(res Result) {
		r.finish(seq, res)
	}
}

// finish stores the result of the command with the given sequence
// number. The command keeps its running state when the recorder no
// longer holds it.
func (r *Recorder) finish(seq uint64, res Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.entries {
		if r.entries[i].seq != seq {
			continue
		}
		r.entries[i].ExitCode = res.ExitCode
		r.entries[i].Err = res.Err
		r.entries[i].Output = res.Output
		r.entries[i].Running = false
		r.entries[i].Duration = time.Since(r.entries[i].At)
		return
	}
}

// trimLocked drops the oldest entries over the capacity.
func (r *Recorder) trimLocked() {
	if len(r.entries) <= r.cap {
		return
	}
	drop := len(r.entries) - r.cap
	r.entries = append(r.entries[:0], r.entries[drop:]...)
}

// Entries returns a copy of the recorded entries, oldest first.
func (r *Recorder) Entries() []Entry {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Entry, len(r.entries))
	copy(out, r.entries)
	return out
}

// Len returns the number of recorded entries.
func (r *Recorder) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// Reset drops all recorded entries.
func (r *Recorder) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = nil
}

// theGlobal holds the global recorder. The command hot path reads it
// without a lock.
var theGlobal atomic.Pointer[Recorder]

// Default returns the global recorder. It never returns nil.
func Default() *Recorder {
	if r := theGlobal.Load(); r != nil {
		return r
	}
	r := New(defaultCapacity)
	if theGlobal.CompareAndSwap(nil, r) {
		return r
	}
	return theGlobal.Load()
}

// SetDefault replaces the global recorder. A nil argument restores a
// fresh recorder. The tests use this.
func SetDefault(r *Recorder) {
	if r == nil {
		r = New(defaultCapacity)
	}
	theGlobal.Store(r)
}

// gitReadOnly lists the git subcommands that only read. The matching
// needs the full subcommand shape, because `git branch` reads and
// `git branch -d` writes.
var gitReadOnly = map[string]bool{
	"rev-parse":    true,
	"symbolic-ref": true,
	"show-ref":     true,
	"for-each-ref": true,
	"ls-remote":    true,
	"status":       true,
}

// gitReadOnlyExact lists the git subcommands that only read when they
// carry no further argument. `git branch` lists the branches and
// `git branch -d` deletes one.
var gitReadOnlyExact = map[string]bool{
	"branch": true,
	"remote": true,
}

// zellijReadOnly lists the zellij subcommands that only read.
var zellijReadOnly = map[string]bool{
	"list-panes":    true,
	"list-tabs":     true,
	"list-sessions": true,
	"dump-screen":   true,
}

// Quiet reports whether a command only reads. The dashboard polls the
// read-only commands every second, so the console marks them.
//
// The match is exact. A command that changes state is never quiet,
// even when its subcommand name looks like a read-only name.
func Quiet(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	switch base(argv[0]) {
	case "git":
		return gitQuiet(argv)
	case "zellij":
		return zellijQuiet(argv)
	}
	return false
}

// base returns the program name without its directory.
func base(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// gitQuiet reports whether a git command only reads.
func gitQuiet(argv []string) bool {
	rest := argv[1:]
	// Skip the global options and their values. `-C` takes a path.
	for len(rest) > 0 {
		switch rest[0] {
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace":
			rest = rest[1:]
			if len(rest) == 0 {
				return false
			}
			rest = rest[1:]
		case "--exec-path", "--super-prefix":
			rest = rest[1:]
		default:
			if strings.HasPrefix(rest[0], "-") {
				rest = rest[1:]
				continue
			}
			goto subcommand
		}
	}
	return false

subcommand:
	sub := rest[0]
	args := rest[1:]
	if gitReadOnly[sub] {
		return true
	}
	if gitReadOnlyExact[sub] {
		// The command reads only when it carries no argument.
		return len(args) == 0
	}
	if sub == "worktree" {
		// `git worktree list` reads. The other forms write.
		return len(args) > 0 && args[0] == "list"
	}
	return false
}

// zellijQuiet reports whether a zellij command only reads.
func zellijQuiet(argv []string) bool {
	rest := argv[1:]
	// `zellij --session <name> action <subcommand>` and
	// `zellij <subcommand>` are both used by the driver.
	if len(rest) > 0 && rest[0] == "--session" {
		rest = rest[1:]
		if len(rest) == 0 {
			return false
		}
		rest = rest[1:]
	}
	if len(rest) > 0 && rest[0] == "action" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return false
	}
	return zellijReadOnly[rest[0]]
}
