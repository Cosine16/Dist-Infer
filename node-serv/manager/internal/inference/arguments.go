package inference

import (
	"fmt"
	"strconv"

	"github.com/Cosine16/Dist-Infer/node-serv/manager/internal/profiles"
)

// Arguments maps an immutable profile snapshot to argv without invoking a shell.
func Arguments(path, alias, host string, port int, p profiles.Profile) []string {
	s, a := p.Startup, p.Sampling
	flash := "off"
	if s.FlashAttention {
		flash = "on"
	}
	args := []string{
		"--model", path, "--alias", alias, "--host", host, "--port", strconv.Itoa(port), "--metrics",
		"--ctx-size", fmt.Sprint(s.ContextSize), "--parallel", fmt.Sprint(s.Parallel),
		"--threads", fmt.Sprint(s.Threads), "--batch-size", fmt.Sprint(s.BatchSize),
		"--n-gpu-layers", fmt.Sprint(s.GpuLayers), "--flash-attn", flash,
		"--cache-type-k", s.CacheTypeK, "--cache-type-v", s.CacheTypeV,
		"--temp", fmt.Sprint(a.Temperature), "--top-k", fmt.Sprint(a.TopK),
		"--top-p", fmt.Sprint(a.TopP), "--min-p", fmt.Sprint(a.MinP),
		"--predict", fmt.Sprint(a.MaxTokens), "--seed", fmt.Sprint(a.Seed),
	}
	// Zero is the omitted value in existing profiles. llama.cpp requires a positive penalty.
	if a.RepeatPenalty > 0 {
		args = append(args, "--repeat-penalty", fmt.Sprint(a.RepeatPenalty))
	}
	return args
}
