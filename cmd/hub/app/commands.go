package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/devXpro/mcp-gatekeeper/adminsock"
	"github.com/devXpro/mcp-gatekeeper/tunnel/cloudflare"

	"github.com/devXpro/family-hub/internal/config"
	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/identity"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// checkTimeout bounds the status command's checks.
const checkTimeout = 10 * time.Second

// keyRing is the part of *identity.Keys the commands use.
type keyRing interface {
	Rotate() (string, error)
	JWKS() []byte
}

type commandParams struct {
	fx.In

	Config   config.Config
	Keys     *identity.Keys
	Store    core.Store
	Deployer core.Deployer
	Modules  core.ModuleRegistry
	Flows    *modules.Service
	Admin    *adminsock.Registry
	Log      *zap.Logger
	Clock    core.Clock `optional:"true"`
}

// Tunnel names: the prefix of a tunnel `cloudflare connect` creates (an existing one is reused by its record), and
// how the operator starts and stops its connector.
const (
	tunnelNamePrefix = "family-hub-"
	tunnelStartHint  = "docker compose restart cloudflared"
	tunnelStopHint   = "docker compose stop cloudflared"
)

// addCommands adds the `hub admin` commands to the admin socket: status, rotate-identity, cloudflare connect and
// disconnect, module install. The gatekeeper's auth adds setup-link and reset-access. There are no legacy-key
// commands.
func addCommands(p commandParams) error {
	tunnel, err := newTunnel(p.Config)
	if err != nil {
		return err
	}
	c := &cmds{
		cfg: p.Config, keys: p.Keys, st: p.Store, dep: p.Deployer, reg: p.Modules, mods: p.Flows,
		log: p.Log.Named("admin"), now: p.Clock, tunnel: tunnel,
	}
	if c.now == nil {
		c.now = time.Now
	}
	return p.Admin.Add(c.list()...)
}

// newTunnel is the flow of `hub admin cloudflare connect` and `disconnect` (the gatekeeper's tunnel/cloudflare).
func newTunnel(cfg config.Config) (*cloudflare.Connector, error) {
	return cloudflare.New(cloudflare.Options{
		Runner: cloudflare.ExecRunner{Binary: cfg.Cloudflared}, Dir: cfg.TunnelDir, Service: cfg.TunnelService,
		NamePrefix: tunnelNamePrefix, StartHint: tunnelStartHint, StopHint: tunnelStopHint,
	})
}

type cmds struct {
	cfg    config.Config
	keys   keyRing
	st     core.Store
	dep    core.Deployer
	reg    core.ModuleRegistry
	mods   *modules.Service
	log    *zap.Logger
	now    core.Clock
	tunnel *cloudflare.Connector

	tunnelOp latest     // the cloudflare connect or disconnect that runs
	installs installing // the module installs this hub started, to wait for again
	// pollEvery is how often `module install` asks for its job; 0 is installPoll. regWait is how long it waits for
	// the registry to show the module running; 0 is registryWait.
	pollEvery time.Duration
	regWait   time.Duration
}

func (c *cmds) list() []adminsock.Command {
	return []adminsock.Command{
		{Name: "status", Summary: "show the hub's state: database, superadmin, keys, deployer, modules, tunnel",
			Run: c.status},
		{Name: "rotate-identity", Summary: "replace the key that signs the identity of module calls",
			Run: c.rotateIdentity},
		{Name: "cloudflare connect", Usage: "--hostname <host> [--overwrite-dns]",
			Summary: "create the Cloudflare Tunnel of the hub's hostname (prints an authorization link)",
			Run:     c.cloudflareConnect},
		{Name: "cloudflare disconnect",
			Summary: "delete the hub's Cloudflare Tunnel and its DNS record (prints an authorization link)",
			Run:     c.cloudflareDisconnect},
		{Name: "module install", Usage: "[--if-missing] [--timeout <duration>] <repo>@<ref>",
			Summary: "install a module from an allowed repo, as Admin → Install a module does, and wait until it runs",
			Run:     c.moduleInstall},
	}
}

// parseFlags parses args into fs; extra words are a usage error.
func parseFlags(fs *flag.FlagSet, args []string) error {
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", adminsock.ErrUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected %q", adminsock.ErrUsage, strings.Join(fs.Args(), " "))
	}
	return nil
}

func (c *cmds) audit(ctx context.Context, e core.AuditEntry) {
	e.At = c.now().UTC()
	if err := c.st.Audit().Append(ctx, e); err != nil {
		c.log.Error("cannot audit", zap.String("action", e.Action), zap.Error(err))
	}
}

// --- status ---

func (c *cmds) status(ctx context.Context, inv adminsock.Invocation) error {
	if err := parseFlags(flag.NewFlagSet("status", flag.ContinueOnError), inv.Args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	w := tabwriter.NewWriter(inv.Out, 0, 4, 2, ' ', 0)
	row := func(k, v string) { _, _ = fmt.Fprintf(w, "%s\t%s\n", k, v) }

	row("public URL", c.cfg.PublicURL)
	if n, err := c.st.People().CountSuperadmins(ctx); err != nil {
		row("database", "error: "+err.Error())
	} else {
		row("database", "ok")
		if n == 0 {
			row("superadmin", "none yet: run `hub admin setup-link`")
		} else {
			row("superadmin", "set")
		}
	}
	row("identity keys", strings.Join(kids(c.keys.JWKS()), ", "))
	if infos, err := c.dep.Modules(ctx); err != nil {
		row("deployer", "unreachable: "+err.Error())
	} else {
		row("deployer", fmt.Sprintf("ok, %d modules", len(infos)))
	}
	if mods, err := c.reg.List(ctx); err != nil {
		row("modules", "error: "+err.Error())
	} else if len(mods) == 0 {
		row("modules", "none deployed")
	} else {
		for i, m := range mods {
			k := ""
			if i == 0 {
				k = "modules"
			}
			row(k, fmt.Sprintf("%s %s %s", m.ID, m.State, short(m.Commit)))
		}
	}
	rec, err := cloudflare.ReadRecord(c.cfg.TunnelDir)
	if err != nil {
		row("tunnel", "error: "+err.Error())
	} else {
		row("tunnel", c.tunnelState(rec))
	}
	return w.Flush()
}

// tunnelState is the status row of the tunnel, in the words of the stack's edge (FH_EDGE). "<host> via <name> (<id>)"
// is the connected tunnel's, whatever the edge: the installer reads it.
func (c *cmds) tunnelState(rec cloudflare.Record) string {
	connect := "`hub admin cloudflare connect --hostname " + c.cfg.Host() + "`"
	if rec.Hostname != "" {
		s := fmt.Sprintf("%s via %s (%s)", rec.Hostname, rec.Name, rec.ID)
		if c.cfg.Edge == config.EdgeCaddy || c.cfg.Edge == config.EdgeProxy {
			s += fmt.Sprintf(", left from tunnel mode: this stack runs in %s mode (`hub admin cloudflare disconnect` "+
				"removes the tunnel)", c.cfg.Edge)
		}
		return s
	}
	switch c.cfg.Edge {
	case config.EdgeTunnel:
		return "not connected: run " + connect
	case config.EdgeCaddy:
		return "none: Caddy serves the hub (Caddy mode)"
	case config.EdgeProxy:
		return "none: your reverse proxy serves the hub (proxy mode)"
	default:
		return "not connected (Cloudflare Tunnel mode needs " + connect + "; Caddy and proxy mode need none)"
	}
}

// kids lists the key ids of a JWKS document.
func kids(jwks []byte) []string {
	var doc contract.JWKS
	if err := json.Unmarshal(jwks, &doc); err != nil {
		return []string{"unreadable"}
	}
	var out []string
	for _, k := range doc.Keys {
		out = append(out, k.Kid)
	}
	return out
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// --- rotate-identity ---

func (c *cmds) rotateIdentity(ctx context.Context, inv adminsock.Invocation) error {
	if err := parseFlags(flag.NewFlagSet("rotate-identity", flag.ContinueOnError), inv.Args); err != nil {
		return err
	}
	kid, err := c.keys.Rotate()
	if err != nil {
		return err
	}
	c.audit(ctx, core.AuditEntry{Action: "admin.identity.rotate", Target: kid})
	_, _ = fmt.Fprintf(inv.Out, "The identity key is now %s. The previous key stays in identity.jwks for %s.\n",
		kid, identity.Overlap)
	return nil
}

// --- cloudflare connect ---

func (c *cmds) cloudflareConnect(ctx context.Context, inv adminsock.Invocation) error {
	var host string
	var overwrite bool
	fs := flag.NewFlagSet("cloudflare connect", flag.ContinueOnError)
	fs.StringVar(&host, "hostname", "", "")
	fs.BoolVar(&overwrite, "overwrite-dns", false, "")
	if err := parseFlags(fs, inv.Args); err != nil {
		return err
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return fmt.Errorf("%w: --hostname is required (the host of FH_PUBLIC_URL, %s)", adminsock.ErrUsage, c.cfg.Host())
	}
	if host != c.cfg.Host() {
		return fmt.Errorf("%w: --hostname %s is not the host of FH_PUBLIC_URL (%s); passkeys and connector URLs bind "+
			"to that one, so change FH_PUBLIC_URL first", adminsock.ErrUsage, host, c.cfg.Host())
	}
	done, err := c.tunnelOp.take(ctx, inv.Out, c.tunnel.StopLogin)
	if err != nil {
		return err
	}
	defer done()
	rec, err := c.tunnel.Connect(ctx, cloudflare.ConnectOptions{Hostname: host, OverwriteDNS: overwrite}, inv.Out)
	if errors.Is(err, cloudflare.ErrHostname) {
		return fmt.Errorf("%w: %w", adminsock.ErrUsage, err)
	}
	if err != nil {
		return err
	}
	c.audit(ctx, core.AuditEntry{Action: "admin.cloudflare.connect", Target: rec.Hostname,
		Detail: map[string]string{"tunnel": rec.ID}})
	return nil
}

// --- cloudflare disconnect ---

func (c *cmds) cloudflareDisconnect(ctx context.Context, inv adminsock.Invocation) error {
	if err := parseFlags(flag.NewFlagSet("cloudflare disconnect", flag.ContinueOnError), inv.Args); err != nil {
		return err
	}
	done, err := c.tunnelOp.take(ctx, inv.Out, c.tunnel.StopLogin)
	if err != nil {
		return err
	}
	defer done()
	d, err := c.tunnel.Disconnect(ctx, inv.Out)
	if errors.Is(err, cloudflare.ErrNotConnected) {
		return noTunnel{err}
	}
	// Whatever went is audited, also when the rest failed (the CNAME deleted, then the tunnel not).
	if d.DNSRecordDeleted || d.TunnelDeleted {
		var gone []string
		for _, part := range []struct {
			name string
			ok   bool
		}{{"dns_record", d.DNSRecordDeleted}, {"tunnel", d.TunnelDeleted}, {"files", d.FilesDeleted}} {
			if part.ok {
				gone = append(gone, part.name)
			}
		}
		result := "complete"
		if err != nil {
			result = "partial"
		}
		c.audit(ctx, core.AuditEntry{Action: "admin.cloudflare.disconnect", Target: d.Hostname,
			Detail: map[string]string{"tunnel": d.ID, "deleted": strings.Join(gone, ","), "result": result}})
	}
	return err
}

// noTunnel is a disconnect of a hub without a tunnel: the admin socket's not_found.
type noTunnel struct{ err error }

func (noTunnel) Error() string {
	return "this hub has no Cloudflare Tunnel to disconnect (data/tunnel names none)"
}

func (e noTunnel) Unwrap() []error { return []error{core.ErrNotFound, e.err} }

// latest lets one cloudflare connect or disconnect run at a time, the newest. `docker compose exec` without a terminal
// leaves a command running in the hub when the operator presses Ctrl-C, so an earlier connect may still wait for an
// authorization nobody will give (for up to cloudflared's several minutes); the operator's next try must neither fail
// nor wait for that. A new one stops the earlier one's wait for its authorization (Connector.StopLogin), and only that:
// one past its authorization creates or deletes the tunnel, and is left to finish, which takes seconds, so no tunnel
// is left half made.
type latest struct {
	mu   sync.Mutex
	done chan struct{} // closed when the newest operation has ended; nil when none runs
}

// latestPoll is how often a waiting operation tries StopLogin again: the earlier one may reach its login only now.
const latestPoll = time.Second

// take waits until the earlier operation, if any, has ended, stopping its wait for an authorization (stop) whenever it
// waits for one, and tells out what it does. It returns the function to call when the new operation ends, or the
// context's error.
func (l *latest) take(ctx context.Context, out io.Writer, stop func() bool) (func(), error) {
	done := make(chan struct{})
	l.mu.Lock()
	prev := l.done
	l.done = done
	l.mu.Unlock()
	release := func() {
		close(done)
		l.mu.Lock()
		if l.done == done {
			l.done = nil
		}
		l.mu.Unlock()
	}
	if prev == nil {
		return release, nil
	}
	waiting := false
	tick := time.NewTicker(latestPoll)
	defer tick.Stop()
	for {
		if stop() {
			_, _ = fmt.Fprintln(out, "Stopped an earlier `cloudflare connect` or `disconnect` that waited for its authorization.")
		} else if !waiting {
			waiting = true
			_, _ = fmt.Fprintln(out, "Waiting for an earlier `cloudflare connect` or `disconnect` to end...")
		}
		select {
		case <-prev:
			return release, nil
		case <-ctx.Done():
			// The next one waits for this one, so this one ends only once the earlier one has.
			go func() {
				<-prev
				release()
			}()
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}
