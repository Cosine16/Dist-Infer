package scheduler

import "github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"

// modelResolver resolves public cluster model IDs to their configured backend
// mappings in selection order, using static configuration.
type modelResolver struct {
	mappings map[string][]config.ModelBackend
}

func newModelResolver(models []config.Model) modelResolver {
	mappings := make(map[string][]config.ModelBackend, len(models))
	for _, model := range models {
		mappings[model.ID] = model.Backends
	}
	return modelResolver{mappings: mappings}
}

func (r modelResolver) resolve(publicModel string) ([]config.ModelBackend, bool) {
	mappings, exists := r.mappings[publicModel]
	return mappings, exists
}
