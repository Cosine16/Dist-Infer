package inference

import (
	"slices"
	"testing"

	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/profiles"
)

func TestOptionalRepeatPenalty(t *testing.T) {
	var profile profiles.Profile
	args := func() []string { return Arguments("model.gguf", "chat", "127.0.0.1", 18081, profile) }
	if slices.Contains(args(), "--repeat-penalty") {
		t.Fatal("zero penalty passed to llama-server")
	}
	profile.Sampling.RepeatPenalty = 1.1
	got := args()
	if i := slices.Index(got, "--repeat-penalty"); i < 0 || i+1 >= len(got) || got[i+1] != "1.1" {
		t.Fatal(got)
	}
}
