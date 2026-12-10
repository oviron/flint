package main

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/oviron/flint/internal/build"
	"github.com/oviron/flint/internal/store"
	"github.com/oviron/flint/internal/telemetry"
)

// cmdTelemetry shows or sets the consent to crash reports and statistics.
// A running app takes a change at once.
func cmdTelemetry(args []string) error {
	const usage = "usage: flintctl telemetry status | on [-crashes-only] | off"
	if len(args) == 0 {
		return errors.New(usage)
	}
	dir, err := store.Dir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "telemetry")
	if !telemetry.Enabled(build.Channel) {
		if args[0] == "status" {
			fmt.Println("this copy sends nothing: only Flint's own builds send reports")
			return nil
		}
		return errors.New("this copy sends nothing: only Flint's own builds send reports")
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return errors.New(usage)
		}
		s := telemetry.ReadState(dir, build.Channel)
		word := func(on bool) string {
			switch {
			case !s.Asked:
				return "not asked yet"
			case on:
				return "on"
			}
			return "off"
		}
		fmt.Println("crash reports:", word(s.Crashes))
		fmt.Println("usage statistics:", word(s.Stats))
		fmt.Println("crashes kept on this computer:", len(s.Pending))
		fmt.Println("waiting to be sent:", s.Queued)
		fmt.Println("what is sent:", s.Privacy)
		return nil
	case "on":
		flags := flag.NewFlagSet("telemetry on", flag.ContinueOnError)
		crashesOnly := flags.Bool("crashes-only", false, "send crash reports but no statistics")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New(usage)
		}
		stats := !*crashesOnly
		_, err := telemetry.WriteConsent(dir, ptr(true), &stats)
		return err
	case "off":
		if len(args) != 1 {
			return errors.New(usage)
		}
		_, err := telemetry.WriteConsent(dir, ptr(false), ptr(false))
		return err
	}
	return errors.New(usage)
}

func ptr(b bool) *bool { return &b }
