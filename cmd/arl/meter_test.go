package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestActivityReplay(t *testing.T) {
	db, err := openMeter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := hubServer{db: db, a: &app{now: time.Now}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/activity", h.ingest)
	mux.HandleFunc("GET /api/activity", h.activity)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	home := t.TempDir()
	a := app{home: home, now: time.Now, getenv: func(k string) string {
		if k == "ARL_HUB" {
			return srv.URL
		}
		return ""
	}}
	path := home + "/.claude/projects"
	if err = os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	row := `{"type":"assistant","sessionId":"private","cwd":"/private/demo","timestamp":"` + time.Now().UTC().Format(time.RFC3339) + `","message":{"id":"m1","model":"opus","content":"private","usage":{"input_tokens":10,"cache_read_input_tokens":40,"cache_creation_input_tokens":20,"output_tokens":30}}}`
	for _, s := range []string{row, row + "\n", row + "\n" + row + "\n"} {
		if err = os.WriteFile(path+"/test.jsonl", []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if err = a.syncActivity(); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/activity", nil))
	var events []activity
	if json.Unmarshal(w.Body.Bytes(), &events) != nil || len(events) != 1 || events[0].Input != 70 || events[0].Output != 30 || bytes.Contains(w.Body.Bytes(), []byte("private")) {
		t.Fatal(w.Body)
	}
}

func TestCodexAccounting(t *testing.T) {
	c := cursor{Session: "s"}
	line := `{"type":"event_msg","timestamp":"2026-12-17T15:00:00Z","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":400},"last_token_usage":{"input_tokens":110,"cached_input_tokens":100,"output_tokens":30,"reasoning_output_tokens":20}}}}`
	e, ok := c.parse("codex", []byte(line))
	if !ok || e.Input+e.Output != 140 || e.Cached != 100 || e.Reasoning != 20 {
		t.Fatal(e)
	}
}
func TestPrivateHub(t *testing.T) {
	w := httptest.NewRecorder()
	restrictHub(http.NotFoundHandler(), "owner").ServeHTTP(w, httptest.NewRequest("POST", "/api/activity", strings.NewReader("{}")))
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
