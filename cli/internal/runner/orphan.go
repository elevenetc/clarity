package runner

import (
	"math"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

// stopOrphan ends a worker that a core which died left running, so that two workers never share a worktree. Only a
// process whose command line names the worktree counts: the pid may belong to another process by now.
func stopOrphan(worker doc.Doc, worktree string) {
	number := doc.Num(worker, "pid")
	if math.IsNaN(number) || number <= 0 {
		return
	}
	pid := int(number)
	if !isWorkerOf(pid, worktree) {
		return
	}
	syscall.Kill(pid, syscall.SIGTERM)
	for range 50 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
}

func isWorkerOf(pid int, worktree string) bool {
	output, err := exec.Command("ps", "-ww", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && strings.Contains(string(output), worktree)
}
