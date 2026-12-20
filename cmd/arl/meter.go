package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	_ "modernc.org/sqlite"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func openMeter(dir string) (*sql.DB, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "activity.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS activity(id TEXT PRIMARY KEY, machine TEXT, tool TEXT, project TEXT, model TEXT, session TEXT, at INTEGER, input INTEGER, cached INTEGER, written INTEGER, output INTEGER, reasoning INTEGER);
 CREATE INDEX IF NOT EXISTS activity_time ON activity(at);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil && version == 0 {
		_, err = db.Exec("BEGIN; ALTER TABLE activity ADD COLUMN account TEXT NOT NULL DEFAULT ''; PRAGMA user_version=1; COMMIT;")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (h *hubServer) ingest(w http.ResponseWriter, r *http.Request) {
	var b batch
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&b) != nil || b.Machine == "" || len(b.Events) > 1000 {
		http.Error(w, "invalid batch", 400)
		return
	}
	tx, err := h.db.Begin()
	if err != nil {
		http.Error(w, "database unavailable", 500)
		return
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO activity VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
 output=max(activity.output,excluded.output),
 account=coalesce(nullif(activity.account,''),excluded.account)
 WHERE excluded.output>activity.output OR (activity.account='' AND excluded.account!='')`)
	if err != nil {
		http.Error(w, "prepare failed", 500)
		return
	}
	defer stmt.Close()
	for _, e := range b.Events {
		if len(e.ID) != 64 || len(e.Session) != 64 || (e.Tool != "claude" && e.Tool != "codex") || e.At <= 0 || e.At > time.Now().Unix()+300 || min(e.Input, e.Output, e.Cached, e.Written, e.Reasoning) < 0 || e.Cached > e.Input || e.Reasoning > e.Output {
			http.Error(w, "invalid event", 400)
			return
		}
		if _, err = stmt.Exec(e.ID, b.Machine, e.Tool, e.Project, e.Model, e.Session, e.At, e.Input, e.Cached, e.Written, e.Output, e.Reasoning, e.Account); err != nil {
			http.Error(w, "write failed", 500)
			return
		}
	}
	if tx.Commit() != nil {
		http.Error(w, "commit failed", 500)
		return
	}
	w.WriteHeader(204)
}

func (h *hubServer) activity(w http.ResponseWriter, r *http.Request) {
	since := h.a.now().AddDate(0, 0, -30)
	rows, err := h.db.QueryContext(r.Context(), `SELECT machine,tool,project,model,session,account,at/3600*3600,sum(input),sum(cached),sum(written),sum(output),sum(reasoning),count(*) FROM activity WHERE at>=? GROUP BY machine,tool,project,model,session,account,at/3600 ORDER BY at DESC`, since.Unix())
	if err != nil {
		http.Error(w, "read failed", 500)
		return
	}
	defer rows.Close()
	type row struct {
		Machine, Tool, Project, Model, Session, Account         string
		At, Input, Cached, Written, Output, Reasoning, Requests int64
	}
	out := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.Machine, &x.Tool, &x.Project, &x.Model, &x.Session, &x.Account, &x.At, &x.Input, &x.Cached, &x.Written, &x.Output, &x.Reasoning, &x.Requests) != nil {
			http.Error(w, "scan failed", 500)
			return
		}
		out = append(out, x)
	}
	if rows.Err() != nil {
		http.Error(w, "read failed", 500)
		return
	}
	writeJSON(w, out)
}

func (h *hubServer) windows(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	data := map[string][]sample{}
	for _, t := range reportingTools {
		data[t.name] = readSamples(h.historyPath(t), h.a.now().AddDate(0, 0, -30))
	}
	writeJSON(w, data)
}

// Tailscale Serve supplies the identity header. Only use this on a loopback listener.
func restrictHub(next http.Handler, owner string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if owner != "" && r.Header.Get("Tailscale-User-Login") != owner {
			http.Error(w, "private hub", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type activitySummary struct {
	Tokens   int64 `json:"tokens"`
	Sessions int64 `json:"sessions"`
	Machines int64 `json:"machines"`
	Cached   int64 `json:"cached"`
	Output   int64 `json:"output"`
}

func (h *hubServer) summary(w http.ResponseWriter, r *http.Request) {
	var s activitySummary
	err := h.db.QueryRowContext(r.Context(), `SELECT coalesce(sum(input+output),0),count(distinct session),count(distinct machine),coalesce(sum(cached),0),coalesce(sum(output),0) FROM activity WHERE at>=?`, h.a.now().Add(-24*time.Hour).Unix()).Scan(&s.Tokens, &s.Sessions, &s.Machines, &s.Cached, &s.Output)
	if err != nil {
		http.Error(w, "summary unavailable", 500)
		return
	}
	writeJSON(w, s)
}

func (a *app) cmdStats(args []string) (int, error) {
	o, pos, help, err := parseFlags("stats", args, []flagSpec{{name: "--json"}})
	if err != nil {
		return 0, err
	}
	if help {
		fmt.Fprint(a.stdout, helpText["stats"])
		return exitOK, nil
	}
	if len(pos) != 0 {
		return 0, &usageError{"stats takes no arguments"}
	}
	base := a.hubURL()
	if base == "" {
		return 0, &runtimeError{"no hub configured", "set ARL_HUB or ~/.config/agent-relay/hub"}
	}
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(base + "/api/summary")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("summary: HTTP %d", resp.StatusCode)
	}
	var s activitySummary
	if err = json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return 0, err
	}
	if o["--json"] != "" {
		return exitOK, json.NewEncoder(a.stdout).Encode(s)
	}
	fmt.Fprintf(a.stdout, "Last 24 hours · %d machines · %d sessions\n%d tokens · %d cached input · %d output\n%s\n", s.Machines, s.Sessions, s.Tokens, s.Cached, s.Output, base)
	return exitOK, nil
}
