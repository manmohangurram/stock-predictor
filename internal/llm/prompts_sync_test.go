package llm

import (
	"os"
	"path/filepath"
	"testing"
)

// The prompts are embedded from internal/llm/prompts, but prompts/ is the source of truth.
// A copy that drifts is a prompt edit that never reaches the model.
func TestTheEmbeddedPromptsAreTheSourceOfTruth(t *testing.T) {
	for name := range templates {
		src, err := os.ReadFile(filepath.Join("..", "..", "prompts", name+".md"))
		if err != nil {
			t.Fatalf("%s: read source: %v", name, err)
		}
		embedded, err := promptFS.ReadFile("prompts/" + name + ".md")
		if err != nil {
			t.Fatalf("%s: read embedded: %v", name, err)
		}
		if string(src) != string(embedded) {
			t.Errorf("%s.md differs from prompts/%s.md — copy prompts/ over internal/llm/prompts/",
				name, name)
		}
	}
}
