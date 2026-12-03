// Package deploy embeds the deployment files that `didban install` writes to a host.
package deploy

import "embed"

// Files holds the compose file, Loki config, systemd units and tmpfiles entry.
//
//go:embed compose.yml loki.yaml didban-agent.service didban-agent-risdb.service didban.tmpfiles.conf
var Files embed.FS
