package telemetry

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Record is a crash as a report carries it, and as it is kept on this
// computer while the person has not decided about it.
type Record struct {
	ID string `json:"id"`
	// Process is "app", "core", "helper" or "window"; Kind is "go", "exit",
	// "ips" or "window" (see Crash).
	Process string `json:"process"`
	Kind    string `json:"kind"`
	// Time is when it happened, in Unix seconds, as the windows show it.
	Time int64 `json:"time"`
	// At is when it happened, when that is known; a crash of unknown time,
	// as an earlier one in a crash file read late, is never sent unasked.
	// Record sets a crash with neither to now.
	At time.Time `json:"-"`
	// Type is the error's type: "panic", "SIGSEGV", "EXC_BAD_ACCESS", the
	// exception of the window.
	Type string `json:"type"`
	// Summary is one scrubbed line; what the windows show.
	Summary string `json:"summary"`
	// Frames are the crashing stack, oldest call first; none when there was
	// no stack to read.
	Frames []Frame `json:"frames,omitempty"`
	// Detail is the longer text for the report, scrubbed, at most maxDetail.
	Detail string `json:"detail,omitempty"`
	// Tags are fixed labels, such as the signal.
	Tags map[string]string `json:"tags,omitempty"`
}

// maxDetail is how much text a record keeps for its report.
const maxDetail = 64 << 10

// crash is what the windows are shown of a record.
func (r Record) crash() Crash {
	return Crash{ID: r.ID, Process: r.Process, Kind: r.Kind, Time: r.Time, Summary: r.Summary}
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// pending keeps records in dir, one file each, at most MaxPending; the
// oldest go first.
type pending struct{ dir string }

func (p pending) add(r Record) error {
	if len(r.Detail) > maxDetail {
		r.Detail = r.Detail[len(r.Detail)-maxDetail:]
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(p.dir, r.ID+".json"), data); err != nil {
		return err
	}
	if all := p.list(); len(all) > MaxPending {
		p.remove(all[MaxPending:])
	}
	return nil
}

// list returns the records, newest first; files that do not read are left
// out.
func (p pending) list() []Record {
	entries, _ := os.ReadDir(p.dir)
	var records []Record
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.dir, name))
		var r Record
		if err != nil || json.Unmarshal(data, &r) != nil || r.ID+".json" != name {
			continue
		}
		records = append(records, r)
	}
	slices.SortStableFunc(records, func(a, b Record) int {
		switch {
		case a.Time > b.Time:
			return -1
		case a.Time < b.Time:
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return records
}

// has reports whether the record is still kept.
func (p pending) has(id string) bool {
	_, err := os.Stat(filepath.Join(p.dir, id+".json"))
	return err == nil
}

func (p pending) remove(records []Record) {
	for _, r := range records {
		os.Remove(filepath.Join(p.dir, r.ID+".json"))
	}
}
