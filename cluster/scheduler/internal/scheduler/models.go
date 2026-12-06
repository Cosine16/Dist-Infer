package scheduler

import "github.com/Cosine16/Inblank-AgentBuilder/cluster/scheduler/internal/config"

// modelResolver resolves public cluster model IDs using static configuration.
type modelResolver struct {
	backendModels map[string]string
}

func newModelResolver(models []config.Model) modelResolver {
	backendModels := make(map[string]string, len(models))
	for _, model := range models {
		backendModels[model.ID] = model.BackendModel
	}
	return modelResolver{backendModels: backendModels}
}

func (r modelResolver) resolve(publicModel string) (string, bool) {
	backendModel, exists := r.backendModels[publicModel]
	return backendModel, exists
}
