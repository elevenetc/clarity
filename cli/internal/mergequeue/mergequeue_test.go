package mergequeue_test

import (
	"reflect"
	"testing"

	"github.com/elevenetc/clarity/cli/internal/mergequeue"
)

func TestReadsTheDirtyPathsOfAStatus(t *testing.T) {
	status := " M src/main.go\x00R  new name.go\x00old name.go\x00?? build/\x00 D gone.txt\x00"
	expected := []string{"src/main.go", "new name.go", "build/", "gone.txt"}
	if paths := mergequeue.DirtyPaths(status); !reflect.DeepEqual(paths, expected) {
		t.Fatalf("paths %q", paths)
	}
	if paths := mergequeue.DirtyPaths(""); paths != nil {
		t.Fatalf("paths %q", paths)
	}
}
