package creds

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func withRemote(t *testing.T, f func(context.Context, Kind, string) (string, error)) {
	t.Helper()
	OpenTTY = func() (*Console, error) { return nil, errors.New("pas de terminal") }
	Remote = f
	t.Cleanup(func() { OpenTTY, Remote = openConsole, nil })
}

func TestRemoteAnswersWithoutTerminal(t *testing.T) {
	var kinds []Kind
	withRemote(t, func(_ context.Context, k Kind, q string) (string, error) {
		kinds = append(kinds, k)
		switch {
		case k == KindSecret:
			return "motdepasse", nil
		case k == KindConfirm, k == KindAccess:
			return "o", nil
		case strings.Contains(q, "utilisateur") || strings.Contains(q, "user"):
			return " jdoe\n", nil
		}
		return "texte", nil
	})
	ctx := context.Background()
	if err := CanPrompt(); err != nil {
		t.Fatal(err)
	}
	if ok, err := Confirm("? "); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if s, err := Ask(ctx, "? "); err != nil || s != "texte" {
		t.Fatalf("%q %v", s, err)
	}
	if s, err := AskWithin(WithKind(ctx, KindAccess), "? ", time.Minute); err != nil || s != "o" {
		t.Fatalf("%q %v", s, err)
	}
	if s, err := AskSecret(WithKind(ctx, KindAccess), "? "); err != nil || s != "motdepasse" {
		t.Fatalf("%q %v", s, err)
	}
	p, err := Resolve(ctx, "", "", "", "remote-test")
	if err != nil || p != (Pair{User: "jdoe", Pass: "motdepasse"}) {
		t.Fatalf("%+v %v", p, err)
	}
	want := []Kind{KindConfirm, KindText, KindAccess, KindSecret, KindText, KindSecret}
	if len(kinds) != len(want) {
		t.Fatalf("%v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("%v", kinds)
		}
	}
}

func TestRemoteDeadline(t *testing.T) {
	withRemote(t, func(ctx context.Context, _ Kind, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	if _, err := AskWithin(context.Background(), "? ", 20*time.Millisecond); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("%v", err)
	}
}
