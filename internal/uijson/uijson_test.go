package uijson

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func start(t *testing.T, actions map[string]func()) (*Channel, io.WriteCloser, func() map[string]any) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() { inW.Close(); outW.Close(); outR.Close() })
	sc := bufio.NewScanner(outR)
	return Start(inR, outW, actions), inW, func() map[string]any {
		t.Helper()
		if !sc.Scan() {
			t.Fatal("aucun événement")
		}
		var e map[string]any
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("%v : %s", err, sc.Text())
		}
		return e
	}
}

type reply struct {
	s   string
	err error
}

func ask(ctx context.Context, c *Channel, kind, q string) <-chan reply {
	out := make(chan reply, 1)
	go func() {
		s, err := c.Ask(ctx, kind, q)
		out <- reply{s, err}
	}()
	return out
}

func TestAskAnswered(t *testing.T) {
	c, in, next := start(t, nil)
	got := ask(context.Background(), c, "secret", "\x1b[1mmot de passe\x1b[0m : ")
	e := next()
	if e["kind"] != "ask" || e["type"] != "secret" || e["detail"] != "mot de passe : " || e["deadline"] != nil {
		t.Fatalf("%v", e)
	}
	fmt.Fprintln(in, "pas du JSON")
	fmt.Fprintln(in, `{"id":99,"answer":"autre"}`)
	fmt.Fprintf(in, "{\"id\":%v,\"answer\":\"s3cr\\u00e9t\"}\n", e["id"])
	end := next()
	if end["kind"] != "ask_end" || end["status"] != "answered" || strings.Contains(fmt.Sprint(end), "s3cr") {
		t.Fatalf("%v", end)
	}
	if r := <-got; r.err != nil || r.s != "s3crét" {
		t.Fatalf("%+v", r)
	}
}

func TestAskParallel(t *testing.T) {
	c, in, next := start(t, nil)
	a := ask(context.Background(), c, "text", "a")
	ea := next()
	b := ask(context.Background(), c, "text", "b")
	eb := next()
	fmt.Fprintf(in, "{\"id\":%v,\"answer\":\"B\"}\n", eb["id"])
	next()
	fmt.Fprintf(in, "{\"id\":%v,\"answer\":\"\"}\n", ea["id"])
	next()
	if ra, rb := <-a, <-b; ra.s != "" || ra.err != nil || rb.s != "B" {
		t.Fatalf("%+v %+v", ra, rb)
	}
}

func TestAskExpired(t *testing.T) {
	c, _, next := start(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	got := ask(ctx, c, "access", "commande ?")
	if e := next(); e["deadline"] != 1.0 {
		t.Fatalf("%v", e)
	}
	if e := next(); e["status"] != "expired" {
		t.Fatalf("%v", e)
	}
	if r := <-got; !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatalf("%+v", r)
	}
}

func TestInputClosed(t *testing.T) {
	c, in, next := start(t, nil)
	got := ask(context.Background(), c, "confirm", "?")
	next()
	in.Close()
	if e := next(); e["status"] != "closed" {
		t.Fatalf("%v", e)
	}
	if r := <-got; !errors.Is(r.err, ErrClosed) {
		t.Fatalf("%+v", r)
	}
}

func TestActionsAndEvents(t *testing.T) {
	done := make(chan struct{})
	c, in, next := start(t, map[string]func(){"conclude": func() { close(done) }})
	fmt.Fprintln(in, `{"action":"inconnue"}`)
	fmt.Fprintln(in, `{"action":"conclude"}`)
	<-done
	go c.OpenURL("https://idp.example/auth?a=1&b=2")
	if e := next(); e["kind"] != "open_url" || e["detail"] != "https://idp.example/auth?a=1&b=2" {
		t.Fatalf("%v", e)
	}
	go c.Session("acme-vif-lama", 2)
	if e := next(); e["kind"] != "session" || e["detail"] != "acme-vif-lama" || e["turn"] != 2.0 {
		t.Fatalf("%v", e)
	}
	go c.End(errors.New("échec"))
	if e := next(); e["status"] != "failed" || e["detail"] != "échec" {
		t.Fatalf("%v", e)
	}
}
