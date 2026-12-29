package uijson

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
)

var ErrClosed = errors.New("uijson: input closed")

type event struct {
	Kind     string  `json:"kind"`
	ID       int     `json:"id,omitempty"`
	Type     string  `json:"type,omitempty"`
	Detail   string  `json:"detail,omitempty"`
	Status   string  `json:"status,omitempty"`
	Turn     int     `json:"turn,omitempty"`
	Deadline float64 `json:"deadline,omitempty"`
}

type command struct {
	ID     int     `json:"id"`
	Answer *string `json:"answer"`
	Action string  `json:"action"`
}

type Channel struct {
	out     io.Writer
	mu      sync.Mutex
	next    int
	waiting map[int]chan string
	closed  chan struct{}
}

func Start(in io.Reader, out io.Writer, actions map[string]func()) *Channel {
	c := &Channel{out: out, waiting: map[int]chan string{}, closed: make(chan struct{})}
	go c.read(in, actions)
	return c
}

func (c *Channel) read(in io.Reader, actions map[string]func()) {
	defer close(c.closed)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var cmd command
		if json.Unmarshal(sc.Bytes(), &cmd) != nil {
			continue
		}
		if f := actions[cmd.Action]; cmd.Action != "" && f != nil {
			f()
		}
		if cmd.Answer == nil {
			continue
		}
		c.mu.Lock()
		ch := c.waiting[cmd.ID]
		delete(c.waiting, cmd.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- *cmd.Answer
		}
	}
}

func (c *Channel) write(e event) {
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.out.Write(append(b, '\n'))
}

func (c *Channel) Ask(ctx context.Context, kind, question string) (string, error) {
	ch := make(chan string, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.waiting[id] = ch
	c.mu.Unlock()
	e := event{Kind: "ask", ID: id, Type: kind, Detail: ansi.Strip(question)}
	if d, ok := ctx.Deadline(); ok {
		e.Deadline = math.Round(time.Until(d).Seconds())
	}
	c.write(e)
	status := "answered"
	defer func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
		c.write(event{Kind: "ask_end", ID: id, Status: status})
	}()
	select {
	case s := <-ch:
		return s, nil
	case <-ctx.Done():
		status = "expired"
		return "", ctx.Err()
	case <-c.closed:
		select {
		case s := <-ch:
			return s, nil
		default:
		}
		status = "closed"
		return "", ErrClosed
	}
}

func (c *Channel) OpenURL(u string) {
	c.write(event{Kind: "open_url", Detail: u})
}

func (c *Channel) Session(name string, turn int) {
	c.write(event{Kind: "session", Detail: name, Turn: turn})
}

func (c *Channel) End(err error) {
	e := event{Kind: "end", Status: "ok"}
	if err != nil {
		e.Status, e.Detail = "failed", ansi.Strip(err.Error())
	}
	c.write(e)
}
