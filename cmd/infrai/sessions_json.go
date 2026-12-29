package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/agardenat/infrai/internal/evidence"
	"github.com/agardenat/infrai/internal/i18n"
	"github.com/agardenat/infrai/internal/session"
)

var hiddenFiles = []string{"audit.jsonl", "request.txt", "plan.json", "results.json", "summary.json", "pending.json", "report.md", "oral.txt"}

type sessionSummary struct {
	*session.Session
	Report bool `json:"report"`
}

type turnFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type sessionDetail struct {
	*session.Session
	Turn     int             `json:"turn"`
	Dir      string          `json:"dir"`
	Report   string          `json:"report"`
	Recap    string          `json:"recap,omitempty"`
	Plan     json.RawMessage `json:"plan,omitempty"`
	Results  json.RawMessage `json:"results,omitempty"`
	Summary  json.RawMessage `json:"summary,omitempty"`
	Pending  json.RawMessage `json:"pending,omitempty"`
	Evidence []evidence.Item `json:"evidence"`
	Files    []turnFile      `json:"files"`
}

func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func writeSessions(w io.Writer, all []*session.Session) error {
	out := make([]sessionSummary, 0, len(all))
	for _, s := range all {
		_, err := os.Stat(filepath.Join(s.Dir(), "report.md"))
		out = append(out, sessionSummary{Session: s, Report: err == nil})
	}
	return encodeJSON(w, out)
}

func writeSession(w io.Writer, s *session.Session, turn int) error {
	if turn < 0 || turn > len(s.Turns) {
		return i18n.E("cli.err.no_turn", turn)
	}
	if turn == 0 {
		turn = len(s.Turns)
	}
	d := sessionDetail{Session: s, Turn: turn, Evidence: []evidence.Item{}, Files: []turnFile{}}
	if turn == 0 {
		return encodeJSON(w, d)
	}
	var err error
	if d.Report, err = s.Report(turn); err != nil {
		return err
	}
	if len(s.Turns[turn-1].CVE) > 0 {
		d.Recap = recapOf(reportLanguage(s.Language, d.Report), d.Report)
	}
	d.Report = stripRequest(d.Report)
	d.Dir = s.TurnDir(turn)
	for name, dst := range map[string]*json.RawMessage{"plan.json": &d.Plan, "results.json": &d.Results, "summary.json": &d.Summary, "pending.json": &d.Pending} {
		if data, err := os.ReadFile(filepath.Join(d.Dir, name)); err == nil && json.Valid(data) {
			*dst = data
		}
	}
	for n := 1; n <= turn; n++ {
		if items, err := evidence.Load(filepath.Join(s.TurnDir(n), "evidence")); err == nil {
			d.Evidence = append(d.Evidence, items...)
		}
	}
	entries, err := os.ReadDir(d.Dir)
	if err != nil {
		return err
	}
	report := filepath.Base(s.ReportPath(turn, "md"))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || e.Name() != report && slices.Contains(hiddenFiles, e.Name()) {
			continue
		}
		d.Files = append(d.Files, turnFile{Name: e.Name(), Size: info.Size()})
	}
	return encodeJSON(w, d)
}
