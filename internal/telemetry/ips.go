package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// parseIPS reads a macOS crash report (.ips: a JSON header line, then the
// report as JSON) of the app with the bundle ID given. Only what tells the
// crash apart is taken: the exception, the faulting thread's frames and the
// messages the libraries left; nothing of the machine.
func parseIPS(data []byte, bundleID string, mod time.Time) (Record, bool) {
	first, rest, ok := bytes.Cut(data, []byte("\n"))
	if !ok {
		return Record{}, false
	}
	var header struct {
		BugType   string `json:"bug_type"`
		BundleID  string `json:"bundleID"`
		Timestamp string `json:"timestamp"`
	}
	if json.Unmarshal(first, &header) != nil || header.BugType != "309" || header.BundleID != bundleID {
		return Record{}, false
	}
	var body struct {
		Exception struct {
			Type    string `json:"type"`
			Signal  string `json:"signal"`
			Subtype string `json:"subtype"`
		} `json:"exception"`
		Termination struct {
			Indicator string `json:"indicator"`
		} `json:"termination"`
		ASI            map[string][]string `json:"asi"`
		FaultingThread int                 `json:"faultingThread"`
		Threads        []struct {
			Frames []struct {
				ImageOffset    uint64 `json:"imageOffset"`
				Symbol         string `json:"symbol"`
				SymbolLocation uint64 `json:"symbolLocation"`
				ImageIndex     int    `json:"imageIndex"`
			} `json:"frames"`
		} `json:"threads"`
		UsedImages []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"usedImages"`
	}
	if json.Unmarshal(rest, &body) != nil {
		return Record{}, false
	}
	at := mod
	if t, err := time.Parse("2006-01-02 15:04:05.00 -0700", header.Timestamp); err == nil {
		at = t
	}
	ex := body.Exception
	typ := ex.Type
	if typ == "" {
		typ = "crash"
	}
	summary := typ
	if ex.Signal != "" {
		summary += " (" + ex.Signal + ")"
	}
	if ex.Subtype != "" {
		summary += ": " + ex.Subtype
	}
	rec := Record{Process: "app", Kind: "ips", Time: at.Unix(), At: at, Type: typ, Summary: Scrub(summary)}
	if ex.Signal != "" {
		rec.Tags = map[string]string{"signal": ex.Signal}
	}
	var detail []string
	if body.Termination.Indicator != "" {
		detail = append(detail, "termination: "+body.Termination.Indicator)
	}
	libraries := make([]string, 0, len(body.ASI))
	for library := range body.ASI {
		libraries = append(libraries, library)
	}
	slices.Sort(libraries)
	for _, library := range libraries {
		for _, message := range body.ASI[library] {
			detail = append(detail, library+": "+message)
		}
	}
	rec.Detail = scrubLines(strings.Join(detail, "\n"))
	if t := body.FaultingThread; t >= 0 && t < len(body.Threads) {
		for _, f := range body.Threads[t].Frames {
			frame := Frame{}
			image, path := "?", ""
			if f.ImageIndex >= 0 && f.ImageIndex < len(body.UsedImages) {
				image, path = body.UsedImages[f.ImageIndex].Name, ScrubPath(body.UsedImages[f.ImageIndex].Path)
			}
			frame.Module, frame.File, frame.AbsPath = image, image, path
			if f.Symbol != "" {
				frame.Function = fmt.Sprintf("%s + %d", f.Symbol, f.SymbolLocation)
			} else {
				frame.Function = fmt.Sprintf("%s + 0x%x", image, f.ImageOffset)
			}
			inApp := strings.Contains(path, ".app/")
			frame.InApp = &inApp
			rec.Frames = append(rec.Frames, frame)
		}
		// The report lists the newest call first.
		slices.Reverse(rec.Frames)
	}
	return rec, true
}
