package agent

import (
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"time"

	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/store"
)

// ErrNotRunning: no app of this person runs on this store, so nothing holds
// its state and nothing of it needs to hear of a change.
var ErrNotRunning = errors.New("Flint is not running")

// otherStore is the answer of an app that keeps other data, such as a
// portable copy beside an installed one.
const otherStore = "the running Flint keeps other data"

// Control has the running app do an engine request, on the line its window
// would use, and gives the answer once it is done. The window then shows what
// came of it, and two callers take turns. ErrNotRunning, when there is no app
// to do it.
func Control(req bridge.Request, wait time.Duration) (bridge.Reply, error) {
	conn, err := dial(time.Second)
	if err != nil {
		return bridge.Reply{}, ErrNotRunning
	}
	dir, err := dataDir()
	if err != nil {
		conn.Close()
		return bridge.Reply{}, err
	}
	m := Message{Action: "control", Request: &req, Store: dir}
	reply, err := ask(conn, m, wait)
	switch {
	case err != nil:
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return reply, errors.New("Flint did not answer in time; what was asked may still be done")
		}
		return reply, errors.New("Flint quit before it answered")
	case reply.Error == otherStore, reply.Error == "unknown action "+m.Action:
		// The second is an app from before an update, still running.
		return bridge.Reply{}, ErrNotRunning
	}
	return reply, nil
}

// dataDir is the folder of the data in full: $FLINT_HOME may be relative, and
// two programs need not run in one folder.
func dataDir() (string, error) {
	dir, err := store.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(dir)
}

// control does a request for a client that is no window.
func (a *Agent) control(m Message, reply func(bridge.Reply)) {
	if m.Request == nil {
		reply(bridge.Reply{Error: "no request"})
		return
	}
	if dir, err := dataDir(); err != nil || m.Store != dir {
		reply(bridge.Reply{Error: otherStore})
		return
	}
	req := *m.Request
	switch req.Op {
	case "on", "off":
		a.Model.Turn(req.Op == "on", reply)
	case "mode":
		a.SetMode(req.Text, reply)
	case "select", "port", "protect", "lan", "share", "auth", "dns", "policyWrite", "policyWriteLists", "policyRemove":
		a.Model.Change(req, true, reply)
	case "delay", "exit", "log", "link", "stats", "close":
		a.Model.Aside(req, reply)
	case "subAdd", "subUpdate", "subEdit", "subRemove":
		a.Model.Subscription(req, reply)
	default:
		a.Model.Do(req, true, reply)
	}
}

// ask sends one message with an ID and waits for its reply.
func ask(conn net.Conn, m Message, wait time.Duration) (bridge.Reply, error) {
	defer conn.Close()
	m.ID = 1
	_ = conn.SetDeadline(time.Now().Add(wait))
	if err := json.NewEncoder(conn).Encode(m); err != nil {
		return bridge.Reply{}, err
	}
	lines := newLines(conn)
	for lines.Scan() {
		var e Event
		if json.Unmarshal(lines.Bytes(), &e) != nil || e.Event != "reply" || e.ID != m.ID {
			continue
		}
		if e.Reply == nil {
			return bridge.Reply{}, nil
		}
		return *e.Reply, nil
	}
	if err := lines.Err(); err != nil {
		return bridge.Reply{}, err
	}
	return bridge.Reply{}, errEnded
}
