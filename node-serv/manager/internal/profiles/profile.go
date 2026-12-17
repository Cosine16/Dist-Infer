package profiles

type Startup struct {
	ContextSize    int    `json:"contextSize"`
	GpuLayers      int    `json:"gpuLayers"`
	Threads        int    `json:"threads"`
	Parallel       int    `json:"parallel"`
	BatchSize      int    `json:"batchSize"`
	FlashAttention bool   `json:"flashAttention"`
	CacheTypeK     string `json:"cacheTypeK"`
	CacheTypeV     string `json:"cacheTypeV"`
}

type Sampling struct {
	Temperature   float64 `json:"temperature"`
	TopK          int     `json:"topK"`
	TopP          float64 `json:"topP"`
	MinP          float64 `json:"minP"`
	RepeatPenalty float64 `json:"repeatPenalty"`
	MaxTokens     int     `json:"maxTokens"`
	Seed          int     `json:"seed"`
}

type Profile struct {
	Id       string   `json:"id"`
	Name     string   `json:"name"`
	ModelId  string   `json:"modelId"`
	Runtime  string   `json:"runtime"`
	Startup  Startup  `json:"startup"`
	Sampling Sampling `json:"sampling"`
}

func (p Profile) Valid() bool {
	s, a := p.Startup, p.Sampling
	cache := func(t string) bool { return t == "f16" || t == "q8_0" || t == "q4_0" || t == "bf16" }
	return p.Name != "" && p.Runtime == "llamacpp" &&
		s.ContextSize >= 128 && s.ContextSize <= 1048576 &&
		s.Threads > 0 && s.Threads <= 1024 && s.GpuLayers >= 0 && s.GpuLayers <= 1024 &&
		s.Parallel >= 1 && s.Parallel <= 128 && s.BatchSize >= 1 && s.BatchSize <= 65536 &&
		cache(s.CacheTypeK) && cache(s.CacheTypeV) &&
		a.Temperature >= 0 && a.Temperature <= 2 && a.TopK >= 0 &&
		a.TopP >= 0 && a.TopP <= 1 && a.MinP >= 0 && a.MinP <= 1 &&
		a.RepeatPenalty >= 0 && a.MaxTokens > 0 && a.Seed >= -1
}
