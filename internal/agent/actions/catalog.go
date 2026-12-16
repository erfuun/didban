package actions

import (
	"time"

	"didban/internal/config"
)

// Catalog converts configured agent actions into runnable definitions.
func Catalog(cfg []config.Action) []Def {
	defs := make([]Def, 0, len(cfg))
	for _, a := range cfg {
		defs = append(defs, Def{
			ID:      a.ID,
			Label:   a.Label,
			Project: a.Project,
			Service: a.Service,
			Kind:    a.Kind,
			Argv:    a.Argv,
			Timeout: time.Duration(a.Timeout),
		})
	}
	return defs
}
