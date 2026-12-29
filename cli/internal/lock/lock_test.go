package lock_test

import (
	"errors"
	"os"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/lock"
)

func TestOnlyOneLockAtATimeNamesItsProcess(t *testing.T) {
	dir := t.TempDir()
	if lock.Holder(dir) != 0 {
		t.Fatal("held before")
	}
	first, err := lock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = lock.Acquire(dir)
	var held *lock.HeldError
	if !errors.As(err, &held) || held.PID != os.Getpid() {
		t.Fatalf("error %v", err)
	}
	if lock.Holder(dir) != os.Getpid() {
		t.Fatal("holder")
	}
	first.Release()
	if lock.Holder(dir) != 0 {
		t.Fatal("held after release")
	}
	again, err := lock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	again.Release()
}
