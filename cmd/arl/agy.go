package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Agy exposes model groups, not a user ID. Keep each machine's readings separate.
var agyTool = &tool{name: "agy", title: "Antigravity"}
var reportingTools = []*tool{claudeTool, codexTool, agyTool}

type agyGroup struct {
	Name    string
	Buckets []struct {
		Window    string
		Remaining *float64   `json:"remaining_fraction"`
		Reset     *time.Time `json:"reset_time"`
	}
}

func parseAgy(raw []byte, now time.Time) ([]hubAccount, error) {
	var data struct {
		Status  string
		Command struct{ Data struct{ Groups []agyGroup } }
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	var out []hubAccount
	for _, group := range data.Command.Data.Groups {
		rec := &usageRec{FetchedAt: now, Source: "agy usage"}
		for _, b := range group.Buckets {
			if b.Remaining == nil || *b.Remaining < 0 || *b.Remaining > 1 {
				continue
			}
			l := limitRec{Used: 1 - *b.Remaining, ResetsAt: b.Reset}
			switch b.Window {
			case "weekly":
				l.Key = "seven_day"
				l.WindowSeconds = 604800
			case "5h":
				l.Key = "five_hour"
				l.WindowSeconds = 18000
			default:
				continue
			}
			rec.Limits = append(rec.Limits, l)
		}
		if group.Name != "" && len(rec.Limits) > 0 {
			out = append(out, hubAccount{Tool: "agy", Name: group.Name, Reading: rec})
		}
	}
	if data.Status != "SUCCESS" || len(out) == 0 {
		return nil, fmt.Errorf("no quota groups returned by agy usage")
	}
	return out, nil
}

func (a *app) agyUsage(refresh bool) ([]hubAccount, error) {
	path := filepath.Join(a.stateDir(), "agy.json")
	var cached []hubAccount
	if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &cached) == nil && len(cached) > 0 && cached[0].Reading != nil && !refresh && a.now().Sub(cached[0].Reading.FetchedAt) < 5*time.Minute {
		return cached, nil
	}
	bin := filepath.Join(a.home, ".local/bin/agy")
	if !exists(bin) {
		var err error
		bin, err = exec.LookPath("agy")
		if err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, bin, "usage", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("agy usage unavailable; check your Antigravity login")
	}
	groups, err := parseAgy(raw, a.now())
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(groups)
	if err = writeFileAtomic(path, b, 0600); err != nil {
		return nil, err
	}
	return groups, nil
}
