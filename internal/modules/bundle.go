package modules

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The bundle is one more MCP resource, contract.BundleID ("all", at /mcp/all): one connector that carries the tools
// of every module a person put in it, for an assistant plan that allows a single custom connector. What a person put
// in it is the BundleSelector's to say; this file re-checks it against the registry, for the gateway's bundle door and
// for the consent screen alike.

// BundleSelector says which modules are in person p's bundle now (package bundle's Selection). The registry
// re-checks every one of them (BundleMembers), so a selector may name a module that stopped or that p lost.
type BundleSelector interface {
	Effective(ctx context.Context, p core.Person) ([]core.ModuleID, error)
}

// BundleMember is one module of a person's bundle, as the registry has it now.
type BundleMember struct {
	Module   core.Module
	Manifest contract.Manifest
}

// Name is the module's name as the bundle shows it: the manifest's, else the record's, else the id.
func (m BundleMember) Name() string {
	return cmp.Or(m.Manifest.Name, m.Module.Name, string(m.Module.ID))
}

// BundleMembers returns the modules of p's bundle that run and that p may use now (ModuleRegistry.May): sel's
// modules, re-checked one by one, each once, ordered by when their running version was deployed, the earlier first,
// then by id. That order is the bundle's: it lists the tools in it, and of two tools with one bundle name the earlier
// module's wins. A module the registry no longer knows is left out; any other failure is an error.
func BundleMembers(ctx context.Context, reg core.ModuleRegistry, sel BundleSelector, p core.Person) ([]BundleMember,
	error) {
	ids, err := sel.Effective(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("modules: the bundle of %s: %w", p.ID, err)
	}
	var out []BundleMember
	seen := map[core.ModuleID]bool{}
	for _, id := range ids {
		if seen[id] || id == contract.BundleID {
			continue
		}
		seen[id] = true
		m, man, err := reg.Get(ctx, id)
		switch {
		case errors.Is(err, core.ErrNotFound):
			continue
		case err != nil:
			return nil, fmt.Errorf("modules: %s of the bundle: %w", id, err)
		case m.State != core.ModuleRunning:
			continue
		}
		may, err := reg.May(ctx, p, id)
		switch {
		case err != nil:
			return nil, fmt.Errorf("modules: access to %s of the bundle: %w", id, err)
		case !may:
			continue
		}
		out = append(out, BundleMember{Module: m, Manifest: man})
	}
	slices.SortStableFunc(out, func(a, b BundleMember) int {
		return cmp.Or(a.Module.DeployedAt.Compare(b.Module.DeployedAt), cmp.Compare(a.Module.ID, b.Module.ID))
	})
	return out, nil
}

// BundleTools are the tools of members as the consent screen of the bundle lists them: each manifest tool under its
// bundle name (contract.Manifest.BundleName), its title, access and, as its group, the module's name. A name that is
// longer than MCP allows, or that an earlier member has already, is left out, as the bundle door leaves it out.
func BundleTools(members []BundleMember) []gk.ToolInfo {
	var out []gk.ToolInfo
	taken := map[string]bool{}
	for _, m := range members {
		for _, t := range m.Manifest.Tools {
			name := m.Manifest.BundleName(t.Name)
			if taken[name] || len(name) > contract.MaxToolNameBytes {
				continue
			}
			taken[name] = true
			out = append(out, gk.ToolInfo{Name: name, Title: cmp.Or(t.Title, t.Name), Access: t.Access,
				Group: m.Name()})
		}
	}
	return out
}
