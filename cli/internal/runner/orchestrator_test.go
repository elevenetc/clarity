package runner

import (
	"os"
	"testing"
)

// The app keeps its own copy until it uses the CLI, see docs/roadmap/cli.md.
func TestOrchestratorPromptMatchesTheOneOfTheApp(t *testing.T) {
	data, err := os.ReadFile("../../../app/src/orchestrator.md")
	if os.IsNotExist(err) {
		t.Skip("no app")
	}
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != orchestratorPrompt {
		t.Fatal("cli/internal/runner/orchestrator.md differs from app/src/orchestrator.md")
	}
}
