package config

import "testing"

// The example configs under deploy/ are what an operator copies, so each must
// load and mean what the install guide says.
func TestDeployExamplesLoad(t *testing.T) {
	web, err := LoadAgent("../../deploy/agent.example.json")
	if err != nil {
		t.Fatalf("agent.example.json: %v", err)
	}
	if web.Name != "web" || !web.Docker || len(web.Checks.HTTP) == 0 || len(web.Checks.Exec) == 0 || !web.Checks.Systemd || web.Checks.RabbitMQ == nil {
		t.Errorf("web example = %+v", web)
	}
	if web.Journal || web.Postgres != nil || len(web.Units) != 0 {
		t.Errorf("the web agent has no database or journald: %+v", web)
	}

	db, err := LoadAgent("../../deploy/agent.db.example.json")
	if err != nil {
		t.Fatalf("agent.db.example.json: %v", err)
	}
	if db.Name != "db" || db.Docker || len(db.Checks.Exec) != 0 {
		t.Errorf("db example = %+v", db)
	}
	if !db.Journal || db.Postgres == nil || db.Postgres.User != "didban" || !db.Checks.Postgres || len(db.Checks.Backups) == 0 {
		t.Errorf("db database settings = %+v", db)
	}
	if len(db.Units) != 3 || db.Units[0] != "postgresql@16-main.service" {
		t.Errorf("units = %v", db.Units)
	}

	hub, err := LoadHub("../../deploy/hub.example.json")
	if err != nil {
		t.Fatalf("hub.example.json: %v", err)
	}
	if len(hub.Agents) == 0 {
		t.Error("the hub example lists no agent")
	}
	if hub.PublicURL != "https://192.0.2.10:8443" || hub.Timezone != "UTC" || hub.HeartbeatAt != "08:00" {
		t.Errorf("alert settings of the hub example = %q %q %q", hub.PublicURL, hub.Timezone, hub.HeartbeatAt)
	}
}
