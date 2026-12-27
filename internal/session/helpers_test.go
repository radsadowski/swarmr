package session

import "os/exec"

func execGit(dir string, args []string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	return cmd
}
