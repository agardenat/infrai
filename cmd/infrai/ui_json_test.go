package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agardenat/infrai/internal/access"
	"github.com/agardenat/infrai/internal/browser"
	"github.com/agardenat/infrai/internal/creds"
	"github.com/agardenat/infrai/internal/session"
)

func TestRemoteAccessQuestion(t *testing.T) {
	open := browser.Open
	t.Cleanup(func() { creds.Remote, browser.Open = nil, open })
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defer inW.Close()
	defer outW.Close()
	o := &options{uiJSON: true}
	o.startRemote(inR, outW)
	if !o.progressJSON {
		t.Fatal("progression JSON attendue")
	}
	sc := bufio.NewScanner(outR)
	read := func() (e map[string]any) {
		if !sc.Scan() || json.Unmarshal(sc.Bytes(), &e) != nil {
			t.Errorf("événement illisible : %q", sc.Text())
		}
		return e
	}
	seen := make(chan map[string]any, 2)
	go func() {
		e := read()
		seen <- e
		fmt.Fprintf(inW, "{\"id\":%v,\"answer\":\"t\"}\n", e["id"])
		read()
		seen <- read()
	}()
	ans, err := confirmWithin(60e9)(context.Background(), "Lancer uname -a ?")
	if err != nil || ans != access.Always {
		t.Fatalf("%v %v", ans, err)
	}
	if e := <-seen; e["type"] != "access" || e["deadline"] != 60.0 || e["detail"] != "Lancer uname -a ?" {
		t.Fatalf("%v", e)
	}
	browser.Open("https://idp.example/")
	if e := <-seen; e["kind"] != "open_url" {
		t.Fatalf("%v", e)
	}
}

func TestSessionJSON(t *testing.T) {
	root := t.TempDir()
	s, err := session.Create(root, false, "")
	if err != nil {
		t.Fatal(err)
	}
	_, dir, err := s.NewTurn("état de web01")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteReport(1, "> état de web01\n\n---\n\n# Rapport\nvoir E001"); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(dir, "evidence"), 0o700)
	for name, text := range map[string]string{
		"evidence/index.json": `[{"id":"E001","task":"t1","tool":"ssh_exec","args":"{}","bytes":3,"file":"E001.txt"}]`,
		"plan.json":           `{"tasks":[{"id":"t1","goal":"lire"}]}`,
		"results.json":        `tronqué`,
		"audit.jsonl":         `{}`,
		"schema.png":          `png`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := writeSession(&buf, s, 0); err != nil {
		t.Fatal(err)
	}
	var d struct {
		Name     string
		Turn     int
		Report   string
		Plan     map[string]any
		Results  any
		Evidence []struct{ ID string }
		Files    []struct{ Name string }
	}
	if err := json.Unmarshal(buf.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != s.Name || d.Turn != 1 || d.Report != "# Rapport\nvoir E001" || d.Plan["tasks"] == nil || d.Results != nil || len(d.Evidence) != 1 || d.Evidence[0].ID != "E001" {
		t.Fatalf("%+v", d)
	}
	if len(d.Files) != 2 || d.Files[0].Name != "report.md" || d.Files[1].Name != "schema.png" {
		t.Fatalf("%+v", d.Files)
	}
	if strings.Contains(buf.String(), `"recap"`) {
		t.Fatal("récapitulatif hors mode CVE")
	}
	s.Turns[0].CVE = []string{"CVE-2026-11111"}
	if err := s.WriteReport(1, recapSource); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if err := writeSession(&buf, s, 0); err != nil {
		t.Fatal(err)
	}
	var short struct{ Report, Recap string }
	if err := json.Unmarshal(buf.Bytes(), &short); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(short.Report) != strings.TrimSpace(recapSource) || !strings.Contains(short.Recap, "vm-a") || strings.Contains(short.Recap, "## 6.") {
		t.Fatalf("%+v", short)
	}
	if err := writeSession(io.Discard, s, 2); err == nil {
		t.Fatal("tour absent accepté")
	}
	buf.Reset()
	if err := writeSessions(&buf, []*session.Session{s}); err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Name   string
		Report bool
		Turns  []struct{ Request string }
	}
	if err := json.Unmarshal(buf.Bytes(), &list); err != nil || len(list) != 1 || !list[0].Report || list[0].Turns[0].Request != "état de web01" {
		t.Fatalf("%v %+v", err, list)
	}
}
