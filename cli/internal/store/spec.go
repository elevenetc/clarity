package store

import (
	"os"

	"github.com/elevenetc/clarity/cli/internal/spec"
)

type SpecContent struct {
	Format string     `json:"format"`
	Spec   *spec.Spec `json:"spec,omitempty"`
	Error  string     `json:"error,omitempty"`
	Text   *string    `json:"text,omitempty"`
}

// ReadSpec is nil without a spec. A broken JSON spec comes back as text with the error.
func ReadSpec(directory string) (*SpecContent, error) {
	file := ExistingSpecOf(directory)
	if file == "" {
		return nil, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	text := string(data)
	if file == legacySpecOf(directory) {
		return &SpecContent{Format: "md", Text: &text}, nil
	}
	parsed, err := spec.Parse(data)
	if err != nil {
		return &SpecContent{Format: "json", Error: "Cannot read the spec: " + err.Error(), Text: &text}, nil
	}
	return &SpecContent{Format: "json", Spec: parsed}, nil
}

func readSpecContent(directory string) *spec.Spec {
	content, err := ReadSpec(directory)
	if err != nil || content == nil {
		return nil
	}
	return content.Spec
}
