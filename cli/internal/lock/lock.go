//go:build unix

// Package lock marks the process that drives a task or a project spec, so that two processes never run the same agent.
package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func File(dir string) string { return filepath.Join(dir, "run.lock") }

type Lock struct{ file *os.File }

// HeldError names the process that holds the lock.
type HeldError struct {
	Dir string
	PID int
}

func (e *HeldError) Error() string {
	return fmt.Sprintf("Another process (pid %d) runs %s", e.PID, e.Dir)
}

func open(dir string) (*os.File, error) {
	return os.OpenFile(File(dir), os.O_RDWR|os.O_CREATE, 0o666)
}

func readPID(file *os.File) int {
	data := make([]byte, 32)
	count, _ := file.ReadAt(data, 0)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data[:count])))
	return pid
}

// Acquire fails with a HeldError while another open lock exists, also one of the same process.
func Acquire(dir string) (*Lock, error) {
	file, err := open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pid := readPID(file)
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, &HeldError{Dir: dir, PID: pid}
		}
		return nil, err
	}
	if err := file.Truncate(0); err != nil {
		file.Close()
		return nil, err
	}
	if _, err := file.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
		file.Close()
		return nil, err
	}
	return &Lock{file: file}, nil
}

// Release keeps the file: removing it would let a waiting process lock a file that a third one no longer sees.
func (l *Lock) Release() {
	syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	l.file.Close()
}

// Holder is the pid of the process that holds the lock of the directory, 0 if none does.
func Holder(dir string) int {
	if _, err := os.Stat(File(dir)); err != nil {
		return 0
	}
	held, err := Acquire(dir)
	var heldError *HeldError
	if errors.As(err, &heldError) {
		return max(heldError.PID, 1)
	}
	if err == nil {
		held.Release()
	}
	return 0
}
