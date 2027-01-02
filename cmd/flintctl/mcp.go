package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/build"
)

// An MCP server over stdio (modelcontextprotocol.io): JSON-RPC, a message a
// line. The agent starts it and ends it with its stdin; between calls it does
// nothing. It is written out here because what a server with tools alone
// needs of the protocol is the four methods below.

// mcpVersions are the revisions served, the newest first. A client of a
// later, stateless one falls back to initialize.
var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const mcpInstructions = `Flint is a proxy client. flint_* tools work on this computer; flint_phone_* on an Android phone over adb, with its screen off or in use.
Start with flint_status or flint_list, or with the help command of flint_phone_read. Changes are done and kept when a tool answers.
Server links, configs and subscription addresses are secrets: pass them as the path of a file when there is one. No tool gives them back.`

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func serveMCP(in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	var writing, changing sync.Mutex
	var calls sync.WaitGroup
	defer calls.Wait()
	send := func(r rpcReply) {
		r.Version = "2.0"
		writing.Lock()
		defer writing.Unlock()
		_ = enc.Encode(r)
	}
	lines := bufio.NewReader(in)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 1 {
			var m rpcMessage
			switch {
			case json.Unmarshal(line, &m) != nil:
				send(rpcReply{ID: json.RawMessage("null"), Error: &rpcError{-32700, "not a JSON-RPC message"}})
			case len(m.ID) == 0 || m.Method == "":
				// Notifications, and answers to requests this server never makes.
			case m.Method == "tools/call":
				// Beside the reading, so that a long one does not hold a ping up.
				calls.Go(func() {
					result, rpcErr := callTool(m.Params, &changing)
					send(rpcReply{ID: m.ID, Result: result, Error: rpcErr})
				})
			default:
				result, rpcErr := answerMCP(m)
				send(rpcReply{ID: m.ID, Result: result, Error: rpcErr})
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func answerMCP(m rpcMessage) (any, *rpcError) {
	switch m.Method {
	case "initialize":
		var p struct{ ProtocolVersion string }
		_ = json.Unmarshal(m.Params, &p)
		version := mcpVersions[0]
		if slices.Contains(mcpVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": build.Slug(), "title": build.AppName(), "version": build.Version},
			"instructions":    mcpInstructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	}
	return nil, &rpcError{-32601, "no method " + m.Method}
}

// callTool runs a tool. What goes wrong in it is a result for the agent to
// read; only a call that makes no sense is an error of the protocol.
func callTool(params json.RawMessage, changing *sync.Mutex) (any, *rpcError) {
	var p struct {
		Name      string
		Arguments json.RawMessage
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{-32602, "bad parameters"}
	}
	i := slices.IndexFunc(mcpTools, func(t tool) bool { return t.Name == p.Name })
	if i < 0 {
		return nil, &rpcError{-32602, "no tool " + p.Name}
	}
	t := mcpTools[i]
	if !t.Annotations.ReadOnly {
		changing.Lock()
		defer changing.Unlock()
	}
	if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
		p.Arguments = json.RawMessage("{}")
	}
	result, err := t.run(p.Arguments)
	var text strings.Builder
	if err != nil {
		text.WriteString(err.Error())
	}
	if result != nil {
		if text.Len() > 0 {
			text.WriteByte('\n')
		}
		enc := json.NewEncoder(&text)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(result)
	}
	if text.Len() == 0 {
		text.WriteString("done")
	}
	return map[string]any{
		"content": []any{map[string]any{"type": "text", "text": strings.TrimSpace(text.String())}},
		"isError": err != nil,
	}, nil
}

type tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations hints           `json:"annotations"`

	run func(args json.RawMessage) (any, error)
}

// hints are what a client may go by when it asks the person before a call.
type hints struct {
	ReadOnly    bool `json:"readOnlyHint"`
	Destructive bool `json:"destructiveHint"`
	Idempotent  bool `json:"idempotentHint"`
	OpenWorld   bool `json:"openWorldHint"`
}

// with reads the arguments of a tool into T; a name it does not know is an
// error, so that a slip does not pass for done.
func with[T any](run func(T) (any, error)) func(json.RawMessage) (any, error) {
	return func(raw json.RawMessage) (any, error) {
		var args T
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return nil, fmt.Errorf("bad arguments: %w", err)
		}
		return run(args)
	}
}

func object(properties string, required ...string) json.RawMessage {
	names, _ := json.Marshal(append([]string{}, required...))
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` + properties + `},"required":` + string(names) + `}`)
}

// given is text for a tool: itself, or a file of this computer's, which keeps
// what is secret out of the conversation.
type given struct {
	Text string `json:"text"`
	File string `json:"file"`
}

const givenSchema = `"text":{"type":"string","description":"The text itself; prefer file for anything secret"},"file":{"type":"string","description":"Absolute path of a file that holds it"}`

func (g given) read() (*string, error) {
	switch {
	case g.File != "" && g.Text != "":
		return nil, errors.New("give text or file, not both")
	case g.File == "-":
		return nil, errors.New("file is a path")
	case g.File != "":
		text, err := readInput(g.File)
		return &text, err
	case g.Text != "":
		return &g.Text, nil
	}
	return nil, nil
}

func (g given) need() (string, error) {
	text, err := g.read()
	if err == nil && text == nil {
		err = errors.New("give text or file")
	}
	if err != nil {
		return "", err
	}
	return *text, nil
}

type phoneArgs struct {
	Command string            `json:"command"`
	Params  map[string]string `json:"params"`
	Device  string            `json:"device"`
	Package string            `json:"package"`
	given
}

const phoneSchema = `"params":{"type":"object","additionalProperties":{"type":"string"},"description":"The parameters of the command by name"},` +
	`"device":{"type":"string","description":"The phone as adb devices names it; needed when there are several"},` +
	`"package":{"type":"string","description":"io.github.oviron.flint unless it is a .canary or .dev build"}`

func (a phoneArgs) run(allowed []string) (any, error) {
	if !slices.Contains(allowed, a.Command) {
		return nil, fmt.Errorf("no command %q here: it is one of %s", a.Command, strings.Join(allowed, ", "))
	}
	input, err := a.read()
	if err != nil {
		return nil, err
	}
	p := phone{device: a.Device, pkg: a.Package}
	if p.pkg == "" {
		p.pkg = phonePackage
	}
	result, err := p.run(a.Command, a.Params, input)
	if err != nil || len(result) == 0 {
		return nil, err
	}
	return result, nil
}

var (
	phoneReads   = []string{"help", "status", "profiles", "rules", "groups", "connections", "delay"}
	phoneChanges = []string{"on", "off", "profiles/add", "profiles/replace", "profiles/select", "profiles/update", "profiles/rename",
		"profiles/remove", "rules/set", "groups/select", "connections/close"}
)

func enum(values []string) string {
	b, _ := json.Marshal(values)
	return string(b)
}

var mcpTools = []tool{
	{
		Name: "flint_status", Title: "Flint status",
		Description: "Whether Flint is on, through which server and policy, and in which mode.",
		InputSchema: object(""),
		Annotations: hints{ReadOnly: true, Idempotent: true},
		run:         with(func(struct{}) (any, error) { return shown(readStatus()) }),
	},
	{
		Name: "flint_list", Title: "Flint servers and settings",
		Description: "The servers, routing policies, subscriptions and settings, and which are chosen.",
		InputSchema: object(""),
		Annotations: hints{ReadOnly: true, Idempotent: true},
		run: with(func(struct{}) (any, error) {
			setup, err := readSetup()
			if err != nil {
				return nil, err
			}
			return setup, nil
		}),
	},
	{
		Name: "flint_turn", Title: "Turn Flint on or off, or switch it",
		Description: "Turns the connection on or off, after choosing the server, policy or mode if they are given; what runs moves to the new choice. " +
			"Without on it only chooses. Answers with the status.",
		InputSchema: object(`"on":{"type":"boolean"},"server":{"type":"string","description":"ID or exact name"},"policy":{"type":"string"},` +
			`"mode":{"type":"string","enum":["proxy","system","tun"],"description":"proxy opens a local port only, system also sets the system proxy, ` +
			`tun captures everything and may ask the person for an administrator password once"}`),
		Annotations: hints{Idempotent: true, OpenWorld: true},
		run: with(func(a struct {
			On                   *bool
			Server, Policy, Mode string
		}) (any, error) {
			if a.On != nil && !*a.On {
				// Off first: a choice made for later starts nothing now.
				if _, err := turn(false); err != nil {
					return nil, err
				}
			}
			if a.Server != "" || a.Policy != "" {
				if _, err := engine(bridge.Request{Op: "select", Server: a.Server, Policy: a.Policy}); err != nil {
					return nil, err
				}
			}
			if a.Mode != "" {
				if err := setMode(a.Mode); err != nil {
					return nil, err
				}
			}
			if a.On != nil && *a.On {
				return shown(turn(true))
			}
			return shown(readStatus())
		}),
	},
	{
		Name: "flint_import", Title: "Add servers",
		Description: "Adds servers from links or a Clash config. One with the name of a server already in the group replaces it and keeps its ID.",
		InputSchema: object(givenSchema + `,"group":{"type":"string","description":"The group to put them in"}`),
		Annotations: hints{Idempotent: true},
		run: with(func(a struct {
			given
			Group string
		}) (any, error) {
			text, err := a.need()
			if err != nil {
				return nil, err
			}
			return imported(engine(bridge.Request{Op: "import", Group: a.Group, Text: text}))
		}),
	},
	{
		Name: "flint_remove_server", Title: "Delete a server",
		Description: "Deletes a server by its ID or exact name.",
		InputSchema: object(`"server":{"type":"string"}`, "server"),
		Annotations: hints{Destructive: true},
		run:         with(func(a struct{ Server string }) (any, error) { return cmdRemove([]string{a.Server}) }),
	},
	{
		Name: "flint_subscription", Title: "Add, update or remove a subscription",
		Description: "A subscription is a group of servers filled from an address. add takes the address as text or file; update reads it again; remove deletes it with its servers.",
		InputSchema: object(`"action":{"type":"string","enum":["add","update","remove"]},"name":{"type":"string"},`+givenSchema, "action", "name"),
		Annotations: hints{Destructive: true, OpenWorld: true},
		run: with(func(a struct {
			given
			Action, Name string
		}) (any, error) {
			switch a.Action {
			case "add":
				address, err := a.need()
				if err != nil {
					return nil, err
				}
				return subscriptionRead(engine(bridge.Request{Op: "subAdd", Name: a.Name, Text: strings.TrimSpace(address)}))
			case "update":
				return subscriptionRead(engine(bridge.Request{Op: "subUpdate", Name: a.Name}))
			case "remove":
				return done(engine(bridge.Request{Op: "subRemove", Name: a.Name}))
			}
			return nil, errors.New("action is add, update or remove")
		}),
	},
	{
		Name: "flint_policy", Title: "Read, write or remove a routing policy",
		Description: "A policy is a list of rules in mihomo's form, a line each, first match first: TYPE,VALUE,TARGET, with PROXY, DIRECT or REJECT as the target and MATCH,TARGET last. " +
			"read gives its text; write creates it or puts text in its place, and what runs on it takes it at once.",
		InputSchema: object(`"action":{"type":"string","enum":["read","write","remove"]},"name":{"type":"string"},`+givenSchema, "action", "name"),
		Annotations: hints{Destructive: true, Idempotent: true},
		run: with(func(a struct {
			given
			Action, Name string
		}) (any, error) {
			switch a.Action {
			case "read":
				return cmdPolicy([]string{"show", a.Name})
			case "write":
				text, err := a.need()
				if err != nil {
					return nil, err
				}
				return done(engine(bridge.Request{Op: "policyWrite", Name: a.Name, Text: text}))
			case "remove":
				return done(engine(bridge.Request{Op: "policyRemove", Name: a.Name}))
			}
			return nil, errors.New("action is read, write or remove")
		}),
	},
	{
		Name: "flint_settings", Title: "Change settings",
		Description: "Changes the settings that are given; flint_list shows them. protect keeps traffic from leaving past the tunnel; lan opens the local port to the local network; share sends the devices the system shares its connection with (a hotspot) through the tunnel, in tun mode only; dns is the resolver in tun mode, empty for the default.",
		InputSchema: object(`"port":{"type":"integer","minimum":1,"maximum":65535},"protect":{"type":"boolean"},"lan":{"type":"boolean"},"share":{"type":"boolean"},` +
			`"dns":{"type":"string","description":"An IP address, https://… or tls://…"},"autoConnect":{"type":"boolean","description":"Connect when the app starts"}`),
		Annotations: hints{Idempotent: true},
		run: with(func(a struct {
			Port                             *int
			Protect, LAN, Share, AutoConnect *bool
			DNS                              *string
		}) (any, error) {
			var changes []bridge.Request
			if a.Port != nil {
				changes = append(changes, bridge.Request{Op: "port", Text: fmt.Sprint(*a.Port)})
			}
			for op, on := range map[string]*bool{"protect": a.Protect, "lan": a.LAN, "share": a.Share, "autoConnect": a.AutoConnect} {
				if on != nil {
					changes = append(changes, bridge.Request{Op: op, Text: map[bool]string{true: "on", false: "off"}[*on]})
				}
			}
			if a.DNS != nil {
				changes = append(changes, bridge.Request{Op: "dns", Text: *a.DNS})
			}
			for _, change := range changes {
				if _, err := engine(change); err != nil {
					return nil, fmt.Errorf("%s: %w", change.Op, err)
				}
			}
			return readSetup()
		}),
	},
	{
		Name: "flint_check", Title: "Check the connection",
		Description: "delay measures servers (all of them when none is named, one after another); exit asks what address sites see through what runs; connections lists the open ones and the traffic.",
		InputSchema: object(`"what":{"type":"string","enum":["delay","exit","connections"]},"servers":{"type":"array","items":{"type":"string"},"description":"IDs or names, for delay"}`, "what"),
		Annotations: hints{ReadOnly: true, Idempotent: true, OpenWorld: true},
		run: with(func(a struct {
			What    string
			Servers []string
		}) (any, error) {
			switch a.What {
			case "delay":
				return cmdDelay(a.Servers)
			case "exit":
				return cmdExit(nil)
			case "connections":
				return cmdConnections(nil)
			}
			return nil, errors.New("what is delay, exit or connections")
		}),
	},
	{
		Name: "flint_phone_read", Title: "Ask Flint on the phone",
		Description: "Reads from Flint on an Android phone over adb. help lists every command with its parameters. status, profiles, rules (the network rules), groups; " +
			"delay {group?, proxy?} measures servers; connections {limit?}.",
		InputSchema: object(`"command":{"type":"string","enum":`+enum(phoneReads)+`},`+phoneSchema, "command"),
		Annotations: hints{ReadOnly: true, Idempotent: true, OpenWorld: true},
		run:         with(func(a phoneArgs) (any, error) { return a.run(phoneReads) }),
	},
	{
		Name: "flint_phone_change", Title: "Change Flint on the phone",
		Description: "Changes Flint on an Android phone over adb, with its screen off or in use. on, off. A profile is named by id or exact name: profiles/add {name?, select?=1} and profiles/replace {profile} " +
			"take server links, a subscription address (add only) or a mihomo YAML config as text or file; profiles/select, profiles/update, profiles/remove {profile}; profiles/rename {profile, name}. " +
			"rules/set takes JSON as text or file, its form is in help. groups/select {group, proxy?}. connections/close {id?}.",
		InputSchema: object(`"command":{"type":"string","enum":`+enum(phoneChanges)+`},`+phoneSchema+`,`+givenSchema, "command"),
		Annotations: hints{Destructive: true, OpenWorld: true},
		run:         with(func(a phoneArgs) (any, error) { return a.run(phoneChanges) }),
	},
}
