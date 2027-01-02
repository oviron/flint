// Package store keeps the user's servers, policies and current choice on disk.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flint-proxy/flint/internal/build"
	"github.com/flint-proxy/flint/internal/ingest"
	"github.com/flint-proxy/flint/internal/policy"
	"github.com/flint-proxy/flint/internal/say"
)

// Entry is a stored server. The ID stays the same when the server is imported
// again or renamed, so a selection survives a subscription update.
type Entry struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	ingest.Server
	// Country is where the server lets traffic out, a two-letter code, as a
	// service on the far side last said; empty while not known.
	Country string `json:"country,omitempty"`
	// Asked is when that was last asked, in unix seconds, answered or not.
	Asked int64 `json:"asked,omitempty"`
}

// State is the whole of what the user has set up.
type State struct {
	Servers  []Entry `json:"servers"`
	Selected string  `json:"selected,omitempty"` // server ID
	Policy   string  `json:"policy,omitempty"`   // policy name
	// Subscriptions are the groups that are filled from an address.
	Subscriptions []Subscription `json:"subscriptions,omitempty"`
	// Mode is how the host is served: "tun", "system" or "proxy"; empty is
	// "proxy", the one that changes nothing in the system.
	Mode string `json:"mode,omitempty"`
	// Port is the loopback port for HTTP and SOCKS; zero is DefaultPort.
	Port int `json:"port,omitempty"`
	// LAN opens the local port to the local network; Auth is the
	// user:password it then asks of other devices; empty asks nothing.
	LAN  bool   `json:"lan,omitempty"`
	Auth string `json:"auth,omitempty"`
	// DNS resolves names under the tunnel; empty is the default resolver.
	DNS string `json:"dns,omitempty"`
	// Share lets the devices the system shares its connection with go
	// through the tunnel; the tunnel only.
	Share bool `json:"share,omitempty"`
	// AutoConnect: the app turns the tunnel on when it starts.
	AutoConnect bool `json:"autoConnect,omitempty"`
	// Unprotected turns the full guard off: traffic may then leave past the
	// tunnel, and does when the core dies. Protection is what a new setup gets.
	Unprotected bool `json:"unprotected,omitempty"`
	// HWID is a random RFC 4122 v4 UUID generated once per install and sent
	// as x-hwid when fetching Happ-gated subscriptions.
	HWID string `json:"hwid,omitempty"`
}

// Subscription is a group of servers that comes from an address and is read
// from it again from time to time. Its servers are the entries whose Group is
// its Name.
type Subscription struct {
	Name string `json:"name"`
	// URL usually carries the token of the account: it is a secret.
	URL     string    `json:"url"`
	Updated time.Time `json:"updated,omitempty"`
	// Hours is how often the provider asked to be read; zero means it did not say.
	Hours int `json:"hours,omitempty"`
	// What the provider said about the account: bytes used and allowed, and
	// when it ends, as unix seconds. Zero means it did not say.
	Used   int64 `json:"used,omitempty"`
	Total  int64 `json:"total,omitempty"`
	Expire int64 `json:"expire,omitempty"`
	// Reset is when the traffic counts from zero again, as unix seconds.
	Reset int64 `json:"reset,omitempty"`
	// Announce, Support and Page are the provider's words and its links, both
	// https. Page may be the address of the subscription itself: a secret.
	Announce string `json:"announce,omitempty"`
	Support  string `json:"support,omitempty"`
	Page     string `json:"page,omitempty"`
	// Problem is why the last update failed; empty after one that worked.
	Problem string `json:"problem,omitempty"`
	// Agent is the client name the provider is told; empty is this app's own.
	Agent string `json:"agent,omitempty"`
	// Every is how often to read it, in hours, when the user says so; zero
	// leaves it to the provider.
	Every int `json:"every,omitempty"`
	// Skip leaves out the servers whose name has any of these words in it,
	// written with commas between them.
	Skip string `json:"skip,omitempty"`
}

// DefaultPort is the local port of a new setup, the one Clash clients use.
// DevDefaultPort keeps a side-by-side Flint Dev copy off the main port.
const (
	DefaultPort    = 7890
	DevDefaultPort = 7891
)

// LocalPort is the port in effect.
func (state State) LocalPort() int {
	if state.Port == 0 {
		if build.Dev() {
			return DevDefaultPort
		}
		return DefaultPort
	}
	return state.Port
}

// Store is a directory holding state.json and policies/.
type Store struct{ dir string }

// PortableMark is the file that, beside the program, keeps its data beside it
// too, in PortableData: a copy that is carried from one computer to another.
const (
	PortableMark = "portable"
	PortableData = "data"
)

// Dir is where the data lives: $FLINT_HOME; the data folder beside the
// program when the portable mark lies there; or the user's own folder.
func Dir() (string, error) {
	if dir := os.Getenv("FLINT_HOME"); dir != "" {
		return dir, nil
	}
	if exe, err := os.Executable(); err == nil {
		if dir, ok := portableDir(filepath.Dir(exe)); ok {
			return dir, nil
		}
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	// On Windows the config directory roams with the profile to other
	// machines; credentials stay on this one.
	if local := os.Getenv("LOCALAPPDATA"); runtime.GOOS == "windows" && local != "" {
		base = local
	}
	return filepath.Join(base, build.Slug()), nil
}

// portableDir is the data folder of a portable copy in programDir.
func portableDir(programDir string) (string, bool) {
	if info, err := os.Stat(filepath.Join(programDir, PortableMark)); err != nil || info.IsDir() {
		return "", false
	}
	return filepath.Join(programDir, PortableData), true
}

// Open opens the store in Dir.
func Open() (*Store, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	// Server entries carry credentials: the directory is the user's alone.
	if err := os.MkdirAll(filepath.Join(dir, "policies"), 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// CoreDir is where the core keeps its own files.
func (s *Store) CoreDir() string { return filepath.Join(s.dir, "core") }

func (s *Store) statePath() string { return filepath.Join(s.dir, "state.json") }

// Load returns the saved state; a store never written to is empty, with the
// first built-in policy chosen.
func (s *Store) Load() (State, error) {
	state := State{Policy: policy.BuiltinNames()[0]}
	raw, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return state, say.Errorf("%s is damaged: %w", s.statePath(), err)
	}
	return state, nil
}

// Save replaces the state in one step: a crash leaves the old file or the new.
// writing keeps changes of the state one at a time in this process: each
// reads the state as the one before left it.
var writing sync.Mutex

// Update reads the state, lets edit change it, and saves it, with no other
// change in between. An error from edit saves nothing. Nothing slow belongs
// in edit: a fetch or a call to the helper waits outside.
func (s *Store) Update(edit func(*State) error) error {
	writing.Lock()
	defer writing.Unlock()
	state, err := s.Load()
	if err != nil {
		return err
	}
	if err := edit(&state); err != nil {
		return err
	}
	return s.Save(state)
}

func (s *Store) Save(state State) error {
	keep, drop, err := s.PrepareSave(state)
	if err != nil {
		return err
	}
	defer drop()
	return keep()
}

// PrepareSave marshals state and writes it beside state.json so room and
// permissions are checked before anything takes the change.
func (s *Store) PrepareSave(state State) (keep func() error, drop func(), err error) {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return prepare(s.statePath(), raw)
}

func writeAtomic(path string, data []byte) error {
	keep, drop, err := prepare(path, data)
	if err != nil {
		return err
	}
	defer drop()
	return keep()
}

// prepare writes data beside path: keep puts it in place of path in one step,
// and drop throws away what keep did not use.
func prepare(path string, data []byte) (keep func() error, drop func(), err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return nil, nil, err
	}
	name := tmp.Name()
	drop = func() { os.Remove(name) }
	err = tmp.Chmod(0o600)
	if err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		drop()
		return nil, nil, err
	}
	return func() error { return os.Rename(name, path) }, drop, nil
}

// Put adds a server to a group, or replaces the one with the same name there
// and keeps its ID.
func (state *State) Put(group string, server ingest.Server) Entry {
	for i, e := range state.Servers {
		if e.Group == group && e.Name == server.Name {
			// Another address may let traffic out elsewhere.
			if e.Proxy["server"] != server.Proxy["server"] {
				state.Servers[i].Country, state.Servers[i].Asked = "", 0
			}
			state.Servers[i].Server = server
			return state.Servers[i]
		}
	}
	entry := Entry{ID: newID(), Group: group, Server: server}
	state.Servers = append(state.Servers, entry)
	return entry
}

func newID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func newUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// EnsureHWID returns the persistent per-install UUID, generating and saving
// it on first use.
func (s *Store) EnsureHWID() (string, error) {
	state, err := s.Load()
	if err != nil {
		return "", err
	}
	if state.HWID != "" {
		return state.HWID, nil
	}
	var hwid string
	err = s.Update(func(st *State) error {
		if st.HWID == "" {
			st.HWID = newUUIDv4()
		}
		hwid = st.HWID
		return nil
	})
	return hwid, err
}

// Find takes an ID or a name; a name several groups share is ambiguous.
func (state State) Find(ref string) (Entry, error) {
	var byName []Entry
	for _, e := range state.Servers {
		if e.ID == ref {
			return e, nil
		}
		if e.Name == ref {
			byName = append(byName, e)
		}
	}
	switch len(byName) {
	case 0:
		return Entry{}, say.Errorf("no server %q", ref)
	case 1:
		return byName[0], nil
	}
	ids := make([]string, len(byName))
	for i, e := range byName {
		ids[i] = e.ID + " (" + e.Group + ")"
	}
	return Entry{}, say.Errorf("several servers are named %q, pick one by ID: %s", ref, strings.Join(ids, ", "))
}

var policyName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func (s *Store) policyPath(name string) string {
	return filepath.Join(s.dir, "policies", name+".rules")
}

// Builtin says whether a name is that of a built-in policy.
func (s *Store) Builtin(name string) (policy.Policy, bool) { return policy.Builtin(name) }

// CheckPolicy validates and parses a policy document under a name.
func (s *Store) CheckPolicy(name, text string) (policy.Policy, error) {
	if !policyName.MatchString(name) {
		return policy.Policy{}, say.Errorf("policy name %q: use lower-case letters, digits, - and _", name)
	}
	if _, isBuiltin := policy.Builtin(name); isBuiltin {
		return policy.Policy{}, say.Errorf("%q is a built-in policy and cannot be replaced", name)
	}
	return policy.Parse(name, text)
}

// ImportPolicy checks a policy document and stores it under a name.
func (s *Store) ImportPolicy(name, text string) error {
	if _, err := s.CheckPolicy(name, text); err != nil {
		return err
	}
	return writeAtomic(s.policyPath(name), []byte(text))
}

// PreparePolicy writes a validated policy document beside the one it replaces:
// keep puts it in place, and drop throws it away. A disk without room fails
// here, before anything takes the rules.
func (s *Store) PreparePolicy(name, text string) (keep func() error, drop func(), err error) {
	return prepare(s.policyPath(name), []byte(text))
}

// RemovePolicy deletes an imported policy; the built-in ones stay.
func (s *Store) RemovePolicy(name string) error {
	if _, isBuiltin := policy.Builtin(name); isBuiltin {
		return say.Errorf("%q is a built-in policy and cannot be removed", name)
	}
	if !policyName.MatchString(name) {
		return say.Errorf("no policy %q", name)
	}
	err := os.Remove(s.policyPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return say.Errorf("no policy %q", name)
	}
	return err
}

// PolicyText returns the document of a policy as it was written.
func (s *Store) PolicyText(name string) (string, error) {
	if text, ok := policy.BuiltinText(name); ok {
		return text, nil
	}
	if !policyName.MatchString(name) {
		return "", say.Errorf("no policy %q", name)
	}
	raw, err := os.ReadFile(s.policyPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", say.Errorf("no policy %q", name)
	}
	return string(raw), err
}

// Policy returns a built-in or an imported policy.
func (s *Store) Policy(name string) (policy.Policy, error) {
	if p, ok := policy.Builtin(name); ok {
		return p, nil
	}
	if !policyName.MatchString(name) {
		return policy.Policy{}, say.Errorf("no policy %q", name)
	}
	raw, err := os.ReadFile(s.policyPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return policy.Policy{}, say.Errorf("no policy %q", name)
	}
	if err != nil {
		return policy.Policy{}, err
	}
	return policy.Parse(name, string(raw))
}

// PolicyNames lists the built-in policies, then the imported ones by name.
func (s *Store) PolicyNames() ([]string, error) {
	names := policy.BuiltinNames()
	files, err := os.ReadDir(filepath.Join(s.dir, "policies"))
	if err != nil {
		return nil, err
	}
	var imported []string
	for _, f := range files {
		if name, ok := strings.CutSuffix(f.Name(), ".rules"); ok {
			imported = append(imported, name)
		}
	}
	sort.Strings(imported)
	return append(names, imported...), nil
}
