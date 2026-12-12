package modules

import (
	"context"
	"fmt"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
)

// Catalog is the gatekeeper's resource catalog over the module registry: every module is one MCP resource. It can be
// connected while it is deployed and running, an account may use it while it is visible to the account and switched
// on there (ModuleRegistry.Enabled), and a person of the account while the owner lets them (ModuleRegistry.Allowed).
// It is a gk.PersonalCatalog, so the gatekeeper asks about the person at the consent, the token endpoint and every
// call mcpguard lets through; the gatekeeper finds that out by a type assertion on the very value it is given, so
// pass this value itself, never a wrapper.
func Catalog(reg core.ModuleRegistry) gk.PersonalCatalog { return catalog{reg: reg} }

type catalog struct {
	reg core.ModuleRegistry
}

var _ gk.PersonalCatalog = catalog{}

// Resource is module id as the consent screen shows it: its manifest's name (the record's when the manifest has
// none), description and tools. A module that is not deployed or does not run is core.ErrNotFound.
func (c catalog) Resource(ctx context.Context, id core.ModuleID) (gk.ResourceInfo, error) {
	m, man, err := c.reg.Get(ctx, id)
	if err != nil {
		return gk.ResourceInfo{}, err
	}
	if m.State != core.ModuleRunning {
		return gk.ResourceInfo{}, fmt.Errorf("modules: %s is %s: %w", id, m.State, core.ErrNotFound)
	}
	name := man.Name
	if name == "" {
		name = m.Name
	}
	tools := make([]gk.ToolInfo, 0, len(man.Tools))
	for _, t := range man.Tools {
		tools = append(tools, gk.ToolInfo{Name: t.Name, Title: t.Title, Access: t.Access})
	}
	return gk.ResourceInfo{ID: id, Name: name, Description: man.Description, Tools: tools}, nil
}

// Available reports whether account a may use module id now.
func (c catalog) Available(ctx context.Context, a core.AccountID, id core.ModuleID) (bool, error) {
	return c.reg.Enabled(ctx, a, id)
}

// AllowedFor reports whether person p may use module id, apart from whether it is on for p's account (Available):
// ModuleRegistry.Allowed. The token endpoint calls it inside its store transaction, with the transaction's context;
// it only reads.
func (c catalog) AllowedFor(ctx context.Context, p core.Person, id core.ModuleID) (bool, error) {
	return c.reg.Allowed(ctx, p, id)
}
