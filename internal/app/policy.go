package app

import (
	"strings"

	"github.com/oviron/flint/internal/helper"
	"github.com/oviron/flint/internal/policy"
	"github.com/oviron/flint/internal/say"
	"github.com/oviron/flint/internal/store"
)

// PolicyDoc is a policy opened for reading or editing.
type PolicyDoc struct {
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
	// Text is the rules as they were written.
	Text string `json:"text"`
	// Listed: the rules read as lists, and the lists below say the same as Text.
	Listed bool   `json:"listed"`
	Direct string `json:"direct"`
	Proxy  string `json:"proxy"`
	Block  string `json:"block"`
	// Rest is where everything else goes: PROXY or DIRECT.
	Rest string `json:"rest"`
}

// ReadPolicy opens a policy.
func ReadPolicy(st *store.Store, name string) (PolicyDoc, error) {
	text, err := st.PolicyText(name)
	if err != nil {
		return PolicyDoc{}, err
	}
	_, isBuiltin := policy.Builtin(name)
	doc := PolicyDoc{Name: name, Builtin: isBuiltin, Text: text}
	if parsed, err := policy.Parse(name, text); err == nil {
		if lists, ok := policy.ListsOf(parsed.Rules); ok {
			doc.Listed = true
			doc.Direct = strings.Join(lists.Direct, "\n")
			doc.Proxy = strings.Join(lists.Proxy, "\n")
			doc.Block = strings.Join(lists.Block, "\n")
			doc.Rest = lists.Rest
		}
	}
	return doc, nil
}

// WritePolicy saves a policy from its rules. A tunnel that runs by this
// policy takes the new rules first: rules it refuses are not kept, or the next
// change of anything would apply them unasked.
func WritePolicy(st *store.Store, name, text string) error {
	pol, err := st.CheckPolicy(name, text)
	if err != nil {
		return err
	}
	release, err := st.Hold()
	if err != nil {
		return err
	}
	defer release()
	state, err := st.Load()
	if err != nil {
		return err
	}
	// Only a tunnel of this store that runs by this policy takes the rules
	// at once; another store may share the helper.
	if state.Policy != name {
		return st.ImportPolicy(name, text)
	}
	if !helper.HasLocalSupervisor() && helper.LocalRunning(st.CoreDir()) {
		return say.New("the running app holds the connection; change the policy in the app")
	}
	if status, err := Status(); err != nil || !status.Running || status.Policy != name {
		return st.ImportPolicy(name, text)
	}
	keep, drop, err := st.PreparePolicy(name, text)
	if err != nil {
		return err
	}
	defer drop()
	if _, err := run(state, pol, true); err != nil {
		return err
	}
	if err := keep(); err != nil {
		return say.Errorf("the change runs but was not saved: %w", err)
	}
	return nil
}

// WritePolicyLists saves a policy from its lists.
func WritePolicyLists(st *store.Store, name string, lists policy.Lists) error {
	text, err := lists.Text()
	if err != nil {
		return err
	}
	return WritePolicy(st, name, text)
}
