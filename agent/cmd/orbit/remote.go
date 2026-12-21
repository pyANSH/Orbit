// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Agents on other machines (docs/PROTOCOL.md 46). On a server, cloud VM, second laptop or Raspberry Pi of the same
// tailnet, without an Orbit app (this binary runs headless for mcp, hook and agent-pair):
//
//	orbit agent-pair <pc> <code>      the code from Orbit on the PC (Settings → AI agents → Agents on other machines)
//	orbit mcp --remote <pc>           the MCP server, talking to that PC over Tailscale
//	orbit hook --remote <pc>          Claude Code / Codex hooks, the same
//
// The PC hands out an agent-only token once; it is kept in <ConfigDir>/remote-agents.json (0600, the folder 0700)
// and works only from this machine's Tailscale node, on the agent routes.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// remoteFile is the store of the PCs this machine's agents may reach.
const remoteFile = "remote-agents.json"

type remoteStore struct {
	PCs map[string]remotePCEntry `json:"pcs"` // by remoteKey(host as typed)
}

type remotePCEntry struct {
	URL    string    `json:"url"`   // http://<host>:<port>
	Token  string    `json:"token"` // the agent token (orba_…)
	PC     string    `json:"pc"`    // the PC's name
	ID     string    `json:"id"`    // this machine's id on the PC
	Name   string    `json:"name"`  // what the PC calls this machine
	Paired time.Time `json:"paired"`
}

// remoteTarget is the PC `--remote` names, for an mcpOrbit.
type remoteTarget struct {
	key     string
	url     string
	pc      string
	refused string // a token the PC refused (revoked): not used again until pairing replaces it
}

var remoteHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252})?(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)

// remoteKey is how the store files a host as typed: lower case, no trailing dot.
func remoteKey(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
}

// remoteURL turns "pc", "pc.tailnet.ts.net", "100.64.0.5" or any of them with ":port" into Orbit's address on it.
func remoteURL(host string) (string, error) {
	h := remoteKey(host)
	if !remoteHostRe.MatchString(h) {
		return "", fmt.Errorf("%q is not a host name: use the PC's Tailscale name or address, like mypc or 100.64.0.5", host)
	}
	name, port, err := net.SplitHostPort(h)
	if err != nil {
		name, port = strings.Trim(h, "[]"), strconv.Itoa(model.DefaultPort)
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return "", fmt.Errorf("%q has no usable port", host)
	}
	return "http://" + net.JoinHostPort(name, port), nil
}

var (
	tailnetV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// remoteAllowLoopback lets 127.0.0.1 stand in for a PC (tests run Orbit behind a local listener). Never in a build.
var remoteAllowLoopback = false

// remoteAddrOK: a Tailscale address (the token only ever goes over the tailnet's WireGuard), or loopback in tests.
func remoteAddrOK(ip netip.Addr) bool {
	ip = ip.Unmap()
	return tailnetV4.Contains(ip) || tailnetV6.Contains(ip) || remoteAllowLoopback && ip.IsLoopback()
}

// remoteResolve turns base (remoteURL) into the URL of the PC's Tailscale address: a name is looked up (MagicDNS)
// and only an answer in 100.64.0.0/10 or fd7a:115c:a1e0::/48 is used, so the code and the token never go to a
// machine outside the tailnet over plain http.
func remoteResolve(ctx context.Context, base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	host := u.Hostname()
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return "", fmt.Errorf("can't find %s: is this machine on your tailnet, with MagicDNS on? The PC's Tailscale address (100.x.y.z) works too", host)
		}
		addrs = found
	}
	for _, ip := range addrs {
		if remoteAddrOK(ip) {
			return "http://" + net.JoinHostPort(ip.Unmap().String(), u.Port()), nil
		}
	}
	return "", fmt.Errorf("%s is not a Tailscale address (%v): Orbithread pairs only over your tailnet. Use the PC's Tailscale name or its 100.x.y.z address", host, addrs)
}

func remotePath(dir string) string { return filepath.Join(dir, remoteFile) }

func loadRemote(dir string) remoteStore {
	st := remoteStore{PCs: map[string]remotePCEntry{}}
	if b, err := os.ReadFile(remotePath(dir)); err == nil {
		json.Unmarshal(b, &st)
	}
	if st.PCs == nil {
		st.PCs = map[string]remotePCEntry{}
	}
	return st
}

func saveRemote(dir string, st remoteStore) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(remotePath(dir), append(b, '\n')) // a 0600 temp file renamed into place
}

// useRemote points o at the PC host names: its address and its token in the store instead of this computer's Orbit.
func (o *mcpOrbit) useRemote(host string) error {
	key := remoteKey(host)
	pc, ok := loadRemote(o.dir).PCs[key]
	if !ok || pc.Token == "" {
		return fmt.Errorf("this machine isn't paired with %s: in Orbithread on that PC open Settings → AI agents → Agents on other machines → Add, then run the command it shows here (orbit agent-pair %s <code>)", host, host)
	}
	u, err := url.Parse(pc.URL)
	ip, perr := netip.ParseAddr(u.Hostname())
	if err != nil || perr != nil || u.Scheme != "http" || !remoteAddrOK(ip) { // a store written by hand, or by an older build
		return fmt.Errorf("the stored address of %s (%s) is not a Tailscale address: pair again with orbit agent-pair", host, pc.URL)
	}
	o.remote = &remoteTarget{key: key, url: strings.TrimSuffix(pc.URL, "/"), pc: cmpOr(pc.PC, host)}
	return nil
}

// remoteToken is the token in the store (read each time: a new pairing replaces it while agents run).
func (o *mcpOrbit) remoteToken() string {
	tok := strings.TrimSpace(loadRemote(o.dir).PCs[o.remote.key].Token)
	if tok == o.remote.refused {
		return ""
	}
	return tok
}

func (o *mcpOrbit) errRemoteUnpaired() error {
	return fmt.Errorf("Orbithread on %s doesn't accept this machine (removed, or never paired). Pair it again: in Orbithread on %s, Settings → AI agents → Agents on other machines → Add, then run the command it shows on this machine.", o.remote.pc, o.remote.pc)
}

func (o *mcpOrbit) errRemoteDown() error {
	return fmt.Errorf("Can't reach Orbithread on %s over Tailscale: the PC is off or asleep, Orbithread isn't running there, or this machine is off the tailnet.", o.remote.pc)
}

// remoteInstructions is said to the agent on top of the usual instructions: where "this computer" is.
func (o *mcpOrbit) remoteInstructions() string {
	if o.remote == nil {
		return ""
	}
	return " Orbithread runs on the user's PC " + o.remote.pc + ", not on this machine: \"this computer\" in these tools means " +
		"that PC, and files_put reads files from this machine."
}

// parseRemoteFlag takes `--remote <pc>` / `--remote=<pc>` out of args.
func parseRemoteFlag(args []string) (remote string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--remote" || a == "-remote":
			if i+1 >= len(args) {
				return "", nil, errors.New("--remote needs the PC's Tailscale name")
			}
			remote, i = args[i+1], i+1
		case strings.HasPrefix(a, "--remote="), strings.HasPrefix(a, "-remote="):
			_, remote, _ = strings.Cut(a, "=")
		default:
			rest = append(rest, a)
		}
	}
	return remote, rest, nil
}

// ---- orbit agent-pair --------------------------------------------------------------------------------------

func runAgentPair(args []string) int {
	return agentPair(args, platform.ConfigDir(), os.Stdout, os.Stderr)
}

func agentPair(args []string, dir string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("agent-pair", flag.ContinueOnError)
	fs.SetOutput(errOut)
	forget := fs.Bool("forget", false, "forget the PC: delete this machine's token for it")
	list := fs.Bool("list", false, "list the PCs this machine is paired with")
	name := fs.String("name", "", "what Orbithread calls this machine when its Tailscale name is unknown (default: the host name)")
	fs.Usage = func() {
		fmt.Fprintln(errOut, "usage: orbit agent-pair <pc> <code>   pair this machine's AI agents with Orbithread on that PC (over Tailscale)\n"+
			"       orbit agent-pair --list\n"+
			"       orbit agent-pair --forget <pc>")
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st := loadRemote(dir)
	switch {
	case *list:
		keys := make([]string, 0, len(st.PCs))
		for k := range st.PCs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) == 0 {
			fmt.Fprintln(out, "Not paired with any PC.")
		}
		for _, k := range keys {
			p := st.PCs[k]
			fmt.Fprintf(out, "%s\t%s\t%s\tpaired %s\n", k, p.PC, p.URL, p.Paired.Local().Format("2006-01-02 15:04"))
		}
		return 0
	case *forget:
		if fs.NArg() != 1 {
			fs.Usage()
			return 2
		}
		k := remoteKey(fs.Arg(0))
		if _, ok := st.PCs[k]; !ok {
			fmt.Fprintf(errOut, "Not paired with %s.\n", fs.Arg(0))
			return 1
		}
		delete(st.PCs, k)
		if err := saveRemote(dir, st); err != nil {
			fmt.Fprintln(errOut, "agent-pair:", err)
			return 1
		}
		fmt.Fprintf(out, "Forgot %s. Remove this machine in Orbithread on that PC too (Settings → AI agents → Agents on other machines).\n", fs.Arg(0))
		return 0
	case fs.NArg() != 2:
		fs.Usage()
		return 2
	}
	host, code := fs.Arg(0), fs.Arg(1)
	base, err := remoteURL(host)
	if err != nil {
		fmt.Fprintln(errOut, "agent-pair:", err)
		return 2
	}
	rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
	base, err = remoteResolve(rctx, base)
	rcancel()
	if err != nil {
		fmt.Fprintln(errOut, "agent-pair:", err)
		return 2
	}
	me := strings.TrimSpace(*name)
	if me == "" {
		me, _ = os.Hostname()
	}
	body, _ := json.Marshal(map[string]string{"code": code, "name": me})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/x/v1/remote/pair", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		fmt.Fprintf(errOut, "Can't reach Orbithread on %s (%s): is the PC on, with Orbithread running, and this machine on the same tailnet? (%v)\n", host, base, err)
		return 1
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var r struct {
		Token, ID, Name, PC string
		Ring, Notes         bool
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		fmt.Fprintf(errOut, "Orbithread on %s is too old for agents on other machines. Update it, then try again.\n", host)
		return 1
	case resp.StatusCode == http.StatusForbidden && apiError(b) == "forbidden":
		fmt.Fprintf(errOut, "Orbithread on %s refused this machine: it must be on the same Tailscale account as the PC (not shared in, and tagged only with a tag the PC trusts).\n", host)
		return 1
	case resp.StatusCode != http.StatusOK:
		fmt.Fprintf(errOut, "Orbithread on %s refused: %s\n", host, apiError(b))
		return 1
	case json.Unmarshal(b, &r) != nil || !strings.HasPrefix(r.Token, "orba_"):
		fmt.Fprintf(errOut, "Orbithread on %s gave an unexpected answer.\n", host)
		return 1
	}
	st.PCs[remoteKey(host)] = remotePCEntry{URL: base, Token: r.Token, PC: r.PC, ID: r.ID, Name: r.Name, Paired: time.Now().UTC()}
	if err := saveRemote(dir, st); err != nil {
		fmt.Fprintln(errOut, "Paired, but the token couldn't be saved:", err)
		return 1
	}
	may := "messages, questions, reports and alerts"
	if r.Ring {
		may += ", ringing your phone"
	}
	if r.Notes {
		may += ", Orbithread Notes"
	}
	h := remoteKey(host)
	fmt.Fprintf(out, "Paired with %s as %s (%s). The token is in %s.\n\nAdd Orbithread to the agents on this machine:\n"+
		"  claude mcp add orbit -- orbit mcp --remote %s\n  orbit hook install claude --remote %s --write\n",
		cmpOr(r.PC, host), cmpOr(r.Name, me), may, remotePath(dir), h, h)
	return 0
}
