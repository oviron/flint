// flintctl manages servers and routing policies and drives the tunnel.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/flint-proxy/flint/internal/app"
	"github.com/flint-proxy/flint/internal/bridge"
	"github.com/flint-proxy/flint/internal/build"
	"github.com/flint-proxy/flint/internal/compile"
	"github.com/flint-proxy/flint/internal/store"
)

const usage = `usage:
  flintctl import [-group NAME] [FILE...]   add servers: Throne links or profile JSON, one per line (stdin without FILE)
  flintctl list                             show servers and policies
  flintctl select SERVER [-policy NAME]     choose the server (ID or name) and, optionally, the policy;
                                              a running tunnel moves to the new choice
  flintctl remove SERVER                    delete a server
  flintctl group [-to NAME] SERVER...       move manual servers to a group (omit -to for Added by Hand)
  flintctl policy show NAME                 print the rules of a policy
  flintctl policy import NAME FILE          add a routing policy from a rules file
  flintctl policy remove NAME               delete an imported policy
  flintctl on | off | status                turn the connection on or off, or show it; outside the tunnel it lives
                                              in the app, which on starts without its window
  flintctl sub add NAME URL                 add a group that is filled from a subscription address (-: from stdin)
  flintctl sub list                         show subscriptions: traffic, dates and what the provider says
  flintctl sub update [NAME] | remove NAME  read a subscription again (all that are due without NAME), or delete it
  flintctl mode tun | system | proxy        capture everything, set the system proxy, or only open the local port
  flintctl port N                           the loopback port for HTTP and SOCKS
  flintctl protect on | off                 whether traffic may leave past the tunnel, also when the core dies
  flintctl lan on | off                     let other devices on the local network use the port
  flintctl share on | off                   in TUN mode, send the devices the system shares its connection with
                                              (Internet Sharing, a hotspot) through the tunnel
  flintctl auth < FILE                      user:password other devices give (empty line: none)
  flintctl dns [ADDRESS]                    the resolver in TUN mode: an IP, https://… or tls://… (none: default)
  flintctl autoconnect on | off             connect when the app starts
  flintctl connections | close ID           list the open connections, or close one
  flintctl exit                             ask through the running server what address sites see
  flintctl delay [SERVER...]                measure servers one by one: a connection and a small request
  flintctl helper install | uninstall       set up or remove the privileged helper (run with sudo)
  flintctl core [list] | use mihomo|concord | update [CORE] | remove [CORE]
                                            show the cores, choose one (it is downloaded first), fetch a newer
                                              build, or remove a download; the choice runs from the next start,
                                              in the tunnel once the helper is installed again
  flintctl config -tun [-share] | -local-port N
                                            print the config the core would run (it contains credentials)
  flintctl telemetry status | on [-crashes-only] | off
                                            crash reports and usage statistics: show what is set, send them
                                              (only crash reports with -crashes-only), or send nothing
  flintctl phone [-device ID] COMMAND [NAME=VALUE...] [-input FILE]
                                            ask Flint on an Android phone over adb; phone help lists the commands
  flintctl mcp                              serve this computer and the phone to an AI agent (MCP over stdio)
  flintctl version                          print the version

With -json a command answers with one line of JSON, {"ok":true,"result":...} or {"ok":false,"error":"..."};
config, helper, telemetry and the changes of core have none. While the app is open, commands go through it.
`

// command is one of the commands below: what it did or read, nil for a change
// that says nothing more. A result writes itself for people when it has a text.
type command func(args []string) (any, error)

type texter interface{ text(out, notes io.Writer) }

var commands = map[string]command{
	"import": cmdImport,
	"list": func([]string) (any, error) {
		setup, err := readSetup()
		if err != nil {
			return nil, err
		}
		return setup, nil
	},
	"select":      cmdSelect,
	"group":       cmdGroup,
	"remove":      cmdRemove,
	"policy":      cmdPolicy,
	"on":          func([]string) (any, error) { return shown(turn(true)) },
	"off":         func([]string) (any, error) { return shown(turn(false)) },
	"status":      func([]string) (any, error) { return shown(readStatus()) },
	"exit":        cmdExit,
	"sub":         cmdSub,
	"connections": cmdConnections,
	"close": func(args []string) (any, error) {
		if len(args) != 1 {
			return nil, errors.New("usage: flintctl close ID")
		}
		return done(engine(bridge.Request{Op: "close", Name: args[0]}))
	},
	"mode": func(args []string) (any, error) {
		if len(args) != 1 {
			return nil, errors.New("usage: flintctl mode tun | system | proxy")
		}
		return nil, setMode(args[0])
	},
	"port": func(args []string) (any, error) {
		if len(args) != 1 {
			return nil, errors.New("usage: flintctl port N")
		}
		if _, err := strconv.Atoi(args[0]); err != nil {
			return nil, errors.New("usage: flintctl port N")
		}
		return done(engine(bridge.Request{Op: "port", Text: args[0]}))
	},
	"protect":     onOff("protect"),
	"lan":         onOff("lan"),
	"share":       onOff("share"),
	"autoconnect": onOff("autoConnect"),
	// The password is read from stdin so that it stays out of the
	// process list and the shell history.
	"auth": func(args []string) (any, error) {
		if len(args) != 0 {
			return nil, errors.New("usage: flintctl auth < FILE (one line user:password; empty asks for none)")
		}
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return done(engine(bridge.Request{Op: "auth", Text: strings.TrimRight(line, "\r\n")}))
	},
	"dns": func(args []string) (any, error) {
		if len(args) > 1 {
			return nil, errors.New("usage: flintctl dns [ADDRESS]")
		}
		return done(engine(bridge.Request{Op: "dns", Text: strings.Join(args, "")}))
	},
	"phone": cmdPhone,
}

func main() {
	args, asJSON := takeJSON(os.Args[1:])
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	name, args := args[0], args[1:]
	var result any
	var err error
	if asJSON && (name == "telemetry" || name == "helper" || name == "config" || name == "mcp" || name == "core" && len(args) > 0 && args[0] != "list") {
		writeJSON(os.Stdout, nil, fmt.Errorf("%s has no -json", name))
		os.Exit(2)
	}
	switch name {
	case "version":
		result = version(build.Version)
	// These print as they go.
	case "telemetry":
		err = cmdTelemetry(args)
	case "core":
		if asJSON {
			result, err = coreState()
		} else {
			err = cmdCore(args)
		}
	case "delay":
		useChosenCore()
		if asJSON {
			result, err = cmdDelay(args)
		} else {
			err = measure(args, func(d Delay) { d.text(os.Stdout) })
		}
	case "helper":
		// Runs as root: it must not create the user's store with root as owner.
		err = cmdHelper(args)
	case "config":
		err = cmdConfig(args)
	case "mcp":
		useChosenCore()
		err = serveMCP(os.Stdin, os.Stdout)
	default:
		run, ok := commands[name]
		if !ok {
			fmt.Fprint(os.Stderr, usage)
			os.Exit(2)
		}
		useChosenCore()
		result, err = run(args)
	}
	if asJSON {
		writeJSON(os.Stdout, result, err)
	} else {
		if t, ok := result.(texter); ok && result != nil {
			t.text(os.Stdout, os.Stderr)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "flintctl:", err)
		}
	}
	if err != nil {
		os.Exit(1)
	}
}

// useChosenCore: measurements run the chosen core, as the app's do.
func useChosenCore() {
	if m, err := coreManager(false); err == nil {
		app.ChosenCore = m.Path
	}
}

// done is the end of a change: there is nothing to tell but how it went.
func done(_ bridge.Reply, err error) (any, error) { return nil, err }

// shown leaves out a status that was not read.
func shown(s Status, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return s, nil
}

func onOff(op string) command {
	return func(args []string) (any, error) {
		if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
			return nil, fmt.Errorf("usage: flintctl %s on | off", strings.ToLower(op))
		}
		return done(engine(bridge.Request{Op: op, Text: args[0]}))
	}
}

func cmdImport(args []string) (any, error) {
	flags := flag.NewFlagSet("import", flag.ContinueOnError)
	group := flags.String("group", "default", "group to put the servers in")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	var parts []string
	files := flags.Args()
	if len(files) == 0 {
		files = []string{"-"}
	}
	for _, path := range files {
		text, err := readInput(path)
		if err != nil {
			return nil, err
		}
		if text = strings.TrimSpace(text); text != "" {
			parts = append(parts, text)
		}
	}
	return imported(engine(bridge.Request{Op: "import", Group: *group, Text: strings.Join(parts, "\n")}))
}

// maxInput bounds what is read from a file or stdin.
const maxInput = 4 << 20

// readInput reads a file, or stdin for "-".
func readInput(path string) (string, error) {
	in := os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err == nil && len(raw) > maxInput {
		err = fmt.Errorf("%s is larger than %d MB", path, maxInput>>20)
	}
	return string(raw), err
}

// imported is what an import gave; one that left entries out is an error
// too, with what did come.
func imported(reply bridge.Reply, err error) (any, error) {
	if reply.Imported == nil {
		return nil, err
	}
	result := importResult(*reply.Imported)
	if err == nil && len(result.Failed) > 0 {
		err = fmt.Errorf("%d of %d entries were not imported", len(result.Failed), len(result.Failed)+len(result.Imported))
	}
	return result, err
}

func cmdRemove(args []string) (any, error) {
	if len(args) != 1 {
		return nil, errors.New("usage: flintctl remove SERVER")
	}
	setup, err := readSetup()
	if err != nil {
		return nil, err
	}
	server, err := setup.server(args[0])
	if err != nil {
		return nil, err
	}
	return done(engine(bridge.Request{Op: "remove", Server: server.ID}))
}

func cmdSelect(args []string) (any, error) {
	flags := flag.NewFlagSet("select", flag.ContinueOnError)
	policyName := flags.String("policy", "", "routing policy to switch to")
	// Accept the flag on either side of the server name.
	var ref string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		ref, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if ref == "" && flags.NArg() == 1 {
		ref = flags.Arg(0)
	}
	if ref == "" && *policyName == "" {
		return nil, errors.New("name a server, a policy, or both")
	}
	return done(engine(bridge.Request{Op: "select", Server: ref, Policy: *policyName}))
}

func cmdGroup(args []string) (any, error) {
	flags := flag.NewFlagSet("group", flag.ContinueOnError)
	to := flags.String("to", "", "target group (empty for Added by Hand)")
	var refs []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-to" || args[i] == "--to" {
			flagArgs = append(flagArgs, args[i])
			if i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		if strings.HasPrefix(args[i], "-to=") || strings.HasPrefix(args[i], "--to=") {
			flagArgs = append(flagArgs, args[i])
			continue
		}
		refs = append(refs, args[i])
	}
	if err := flags.Parse(flagArgs); err != nil {
		return nil, err
	}
	refs = append(refs, flags.Args()...)
	if len(refs) == 0 {
		return nil, errors.New("usage: flintctl group [-to NAME] SERVER...")
	}
	setup, err := readSetup()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		server, err := setup.server(ref)
		if err != nil {
			return nil, err
		}
		ids = append(ids, server.ID)
	}
	return done(engine(bridge.Request{Op: "setGroup", Servers: ids, Group: *to}))
}

func cmdSub(args []string) (any, error) {
	switch {
	case len(args) == 1 && args[0] == "list":
		setup, err := readSetup()
		if err != nil {
			return nil, err
		}
		return subscriptionList(setup.Subscriptions), nil
	case len(args) == 3 && args[0] == "add":
		address := args[2]
		if address == "-" {
			// From stdin it stays out of the process list: it is a secret.
			text, err := readInput("-")
			if err != nil {
				return nil, err
			}
			address = strings.TrimSpace(text)
		}
		return subscriptionRead(engine(bridge.Request{Op: "subAdd", Name: args[1], Text: address}))
	case len(args) == 2 && args[0] == "update":
		return subscriptionRead(engine(bridge.Request{Op: "subUpdate", Name: args[1]}))
	case len(args) == 1 && args[0] == "update":
		return done(engine(bridge.Request{Op: "subUpdate"}))
	case len(args) == 2 && args[0] == "remove":
		return done(engine(bridge.Request{Op: "subRemove", Name: args[1]}))
	}
	return nil, errors.New("usage: flintctl sub list | add NAME URL (- reads it from stdin) | update [NAME] | remove NAME")
}

// subscriptionRead is what reading a subscription gave. Entries it could not
// use are the provider's and no failure of the command.
func subscriptionRead(reply bridge.Reply, err error) (any, error) {
	if reply.Imported == nil {
		return nil, err
	}
	return subscriptionResult(*reply.Imported), err
}

// listSubscriptions writes what is known of each subscription. The address and
// the provider's page are left out: they may carry the token of the account.
// So is a support link on the host of either.
func listSubscriptions(w io.Writer, subs []app.Subscription) {
	day := func(unix int64) string { return time.Unix(unix, 0).Format(time.DateOnly) }
	// Names and errors may hold what a provider sent: nothing that moves the
	// cursor of a terminal goes through.
	plain := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.In(r, unicode.Cc, unicode.Cf) {
				return ' '
			}
			return r
		}, s)
	}
	for _, sub := range subs {
		fmt.Fprintf(w, "%s\t%s\n", plain(sub.Name), plain(sub.Host))
		if sub.Updated > 0 {
			fmt.Fprintf(w, "  updated: %s\n", time.Unix(sub.Updated, 0).Format("2006-01-02 15:04"))
		}
		if sub.Problem != "" {
			fmt.Fprintf(w, "  the last update failed: %s\n", plain(sub.Problem))
		}
		if sub.Total > 0 {
			fmt.Fprintf(w, "  traffic: %.2f of %.2f GB used\n", float64(sub.Used)/1e9, float64(sub.Total)/1e9)
		}
		if sub.Reset > 0 {
			fmt.Fprintf(w, "  traffic resets: %s\n", day(sub.Reset))
		}
		if sub.Expire > 0 {
			fmt.Fprintf(w, "  until: %s\n", day(sub.Expire))
		}
		if support := withoutTokens(sub).Support; support != "" {
			fmt.Fprintf(w, "  support: %s\n", support)
		}
		if sub.Announce != "" {
			fmt.Fprintf(w, "  from the provider:\n    %s\n", strings.ReplaceAll(sub.Announce, "\n", "\n    "))
		}
	}
}

// linkHost is the host of a link, as it is compared.
func linkHost(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// cmdDelay measures the named servers, or all of them, one after another.
func cmdDelay(args []string) (any, error) {
	delays := []Delay{}
	err := measure(args, func(d Delay) { delays = append(delays, d) })
	return delays, err
}

func cmdExit([]string) (any, error) {
	reply, err := engine(bridge.Request{Op: "exit"})
	if err != nil || reply.Exit == nil {
		return nil, err
	}
	return exit(*reply.Exit), nil
}

func cmdConnections([]string) (any, error) {
	reply, err := engine(bridge.Request{Op: "stats"})
	if err != nil || reply.Stats == nil {
		return nil, err
	}
	return traffic(*reply.Stats), nil
}

func cmdPolicy(args []string) (any, error) {
	switch {
	case len(args) == 2 && args[0] == "remove":
		return done(engine(bridge.Request{Op: "policyRemove", Name: args[1]}))
	case len(args) == 2 && args[0] == "show":
		reply, err := engine(bridge.Request{Op: "policyRead", Name: args[1]})
		if err != nil || reply.Document == nil {
			return nil, err
		}
		return policyText(*reply.Document), nil
	case len(args) == 3 && args[0] == "import":
		text, err := readInput(args[2])
		if err != nil {
			return nil, err
		}
		return done(engine(bridge.Request{Op: "policyWrite", Name: args[1], Text: text}))
	}
	return nil, errors.New("usage: flintctl policy show NAME | import NAME FILE | remove NAME")
}

// current compiles the config for the selected server and policy.
func current(st *store.Store, args []string, command string) ([]byte, string, error) {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	port := flags.Int("local-port", 0, "loopback port of the HTTP/SOCKS listener")
	tun := flags.Bool("tun", false, "capture the traffic of the whole host")
	share := flags.Bool("share", false, "with -tun: the device MTU for sharing the tunnel")
	if err := flags.Parse(args); err != nil {
		return nil, "", err
	}
	if *port == 0 && !*tun {
		return nil, "", errors.New("say how to capture: -tun or -local-port N")
	}
	state, err := st.Load()
	if err != nil {
		return nil, "", err
	}
	if state.Selected == "" {
		return nil, "", errors.New("no server is selected: flintctl select SERVER")
	}
	entry, err := state.Find(state.Selected)
	if err != nil {
		return nil, "", err
	}
	pol, err := st.Policy(state.Policy)
	if err != nil {
		return nil, "", err
	}
	config, err := compile.Config(compile.Input{Server: entry.Server, Policy: pol, LocalPort: *port, TUN: *tun, OS: runtime.GOOS, RemoteDNS: state.DNS, Share: *share && *tun})
	summary := fmt.Sprintf("server %s, policy %s", entry.Name, pol.Name)
	if *tun {
		summary += ", TUN"
	}
	if *tun && *share {
		summary += ", sharing"
	}
	if *port != 0 {
		summary += fmt.Sprintf(", 127.0.0.1:%d", *port)
	}
	return config, summary, err
}

func cmdConfig(args []string) error {
	st, err := store.Open()
	if err != nil {
		return err
	}
	config, _, err := current(st, args, "config")
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(config)
	return err
}
