package actions

import "didban/internal/agentapi"

// The risweb actions of design spec §7.5. They are fixed here: the agent
// config only switches them on. Adding one means adding a line below, which is
// a code change on purpose.
const (
	afrazProject   = "afraz-prod"
	scholarProject = "scholaratlas-prod"
)

// scholarWorkers are the ScholarAtlas Celery services that can be restarted.
var scholarWorkers = []string{
	"worker", "worker-isc", "worker-scopus", "worker-isc-control",
	"worker-isi", "worker-jcr", "worker-scholar", "worker-pipeline",
}

// Catalog returns the compiled-in actions.
func Catalog() []Def {
	defs := []Def{
		{ID: "afraz-restart-web", Label: "Restart web", Project: afrazProject, Service: "web", Kind: agentapi.ActionRestart},
		{ID: "afraz-restart-celery-worker", Label: "Restart Celery worker", Project: afrazProject, Service: "celery-worker", Kind: agentapi.ActionRestart},
		{
			ID: "afraz-search-reindex", Label: "Rebuild search index", Project: afrazProject, Service: "web",
			Kind: agentapi.ActionExec, Argv: []string{"python", "manage.py", "search_reindex"},
		},
		{
			ID: "afraz-sync-scholaratlas-isi", Label: "Sync ScholarAtlas (ISI)", Project: afrazProject, Service: "celery-worker",
			Kind: agentapi.ActionExec, Argv: []string{"python", "manage.py", "sync_scholaratlas", "--source", "isi"},
		},
	}
	for _, w := range scholarWorkers {
		defs = append(defs, Def{
			ID: "scholaratlas-restart-" + w, Label: "Restart " + w, Project: scholarProject, Service: w,
			Kind: agentapi.ActionRestart,
		})
	}
	return defs
}
