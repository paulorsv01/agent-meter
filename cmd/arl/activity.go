package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only this allowlist leaves the device. Never serialize a transcript or absolute path.
type activity struct {
	ID, Tool, Project, Model, Session, Account    string
	At, Input, Cached, Written, Output, Reasoning int64
}
type cursor struct {
	Offset                                       int64
	Session, Project, Model, OwnerSession, Owner string
}

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (c *cursor) parse(tool string, line []byte) (activity, bool) {
	var d struct {
		Timestamp                                           time.Time
		Type, Cwd, SessionID, AccountUUID, OrganizationUUID string
		Message                                             struct {
			ID, Model string
			Usage     struct {
				Input   int64 `json:"input_tokens"`
				Cached  int64 `json:"cache_read_input_tokens"`
				Written int64 `json:"cache_creation_input_tokens"`
				Output  int64 `json:"output_tokens"`
			}
		}
		Payload struct {
			Type, ID, Cwd, Model string
			Info                 *struct {
				Total struct {
					Tokens int64 `json:"total_tokens"`
				} `json:"total_token_usage"`
				Last struct {
					Input     int64 `json:"input_tokens"`
					Cached    int64 `json:"cached_input_tokens"`
					Written   int64 `json:"cache_write_input_tokens"`
					Output    int64 `json:"output_tokens"`
					Reasoning int64 `json:"reasoning_output_tokens"`
				} `json:"last_token_usage"`
			} `json:"info"`
		}
	}
	var e activity
	if json.Unmarshal(line, &d) != nil {
		return e, false
	}
	if tool == "claude" && d.Type == "session-owner" {
		c.OwnerSession = d.SessionID
		c.Owner = digest(d.AccountUUID + ":" + d.OrganizationUUID)
		return e, false
	}
	if d.Timestamp.IsZero() {
		return e, false
	}
	var key string
	if tool == "codex" {
		p := d.Payload
		switch d.Type {
		case "session_meta":
			c.Session = p.ID
			c.Project = filepath.Base(p.Cwd)
		case "turn_context":
			c.Model = p.Model
			if p.Cwd != "" {
				c.Project = filepath.Base(p.Cwd)
			}
		case "event_msg":
			if p.Type != "token_count" || p.Info == nil {
				return e, false
			}
			u := p.Info.Last
			e.Input = u.Input
			e.Cached = u.Cached
			e.Written = u.Written
			e.Output = u.Output
			e.Reasoning = u.Reasoning
			key = fmt.Sprint(p.Info.Total.Tokens)
		}
	} else if d.Type == "assistant" && d.Message.ID != "" {
		if d.SessionID == c.OwnerSession {
			e.Account = c.Owner
		}
		c.Session = d.SessionID
		c.Project = filepath.Base(d.Cwd)
		c.Model = d.Message.Model
		u := d.Message.Usage
		// Claude excludes cache reads and writes from input, Codex includes cached input.
		e.Input = u.Input + u.Cached + u.Written
		e.Cached = u.Cached
		e.Written = u.Written
		e.Output = u.Output
		key = d.Message.ID
	}
	if key == "" || c.Session == "" || e.Input+e.Output <= 0 {
		return e, false
	}
	e.At = d.Timestamp.Unix()
	e.Tool = tool
	e.Project = c.Project
	e.Model = c.Model
	e.Session = digest(tool + ":" + c.Session)
	e.ID = digest(e.Session + ":" + key)
	return e, true
}

type batch struct {
	Machine string
	Events  []activity
}

func (a *app) sendActivity(events []activity) error {
	b, err := json.Marshal(batch{a.machine(), events})
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Post(a.hubURL()+"/api/activity", "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("activity upload: HTTP %d", resp.StatusCode)
	}
	return nil
}

func scanLog(path, tool string, c *cursor, since int64, emit func(activity) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.Seek(c.Offset, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			return nil
		} // retry incomplete records on the next pass
		if err != nil {
			return err
		}
		c.Offset += int64(len(line))
		if e, ok := c.parse(tool, line); ok && e.At >= since {
			if err := emit(e); err != nil {
				return err
			}
		}
	}
}

func (a *app) syncActivity() error {
	path := filepath.Join(a.stateDir(), "meter-"+digest(a.hubURL()+":"+a.machine())+".json")
	positions := map[string]cursor{}
	if raw, err := os.ReadFile(path); err == nil {
		if err = json.Unmarshal(raw, &positions); err != nil {
			return err
		}
	}
	since := a.now().AddDate(0, 0, -30)
	names := map[string]string{}
	for _, m := range a.accounts(claudeTool) {
		if m.ID != "" {
			names[digest(m.ID)] = m.Name
		}
	}
	var events []activity
	flush := func() error {
		if len(events) == 0 {
			return nil
		}
		if err := a.sendActivity(events); err != nil {
			return err
		}
		events = nil
		return nil
	}
	emit := func(e activity) error {
		e.Account = names[e.Account]
		events = append(events, e)
		if len(events) >= 1000 {
			return flush()
		}
		return nil
	}
	for _, tool := range []string{"codex", "claude"} {
		root := filepath.Join(orDefault(a.getenv("CODEX_HOME"), filepath.Join(a.home, ".codex")), "sessions")
		if tool == "claude" {
			root = filepath.Join(orDefault(a.getenv("CLAUDE_CONFIG_DIR"), filepath.Join(a.home, ".claude")), "projects")
		}
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(root, func(file string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() || !strings.HasSuffix(file, ".jsonl") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.ModTime().Before(since) {
				return nil
			}
			k := digest(file)
			if tool == "claude" {
				k = digest("owner-v1:" + file)
			}
			c := positions[k]
			if c.Offset == info.Size() {
				return nil
			}
			if c.Offset > info.Size() {
				c = cursor{}
			}
			if err := scanLog(file, tool, &c, since.Unix(), emit); err != nil {
				return err
			}
			positions[k] = c
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	b, err := json.Marshal(positions)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b, 0600)
}
