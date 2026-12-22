package modules

import (
	"context"
	"fmt"
	"time"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// Catalog is the gatekeeper's resource catalog over the module registry: every module is one MCP resource. It can be
// connected while it is deployed and running, an account may use it while it is visible to the account and switched
// on there (ModuleRegistry.Enabled), and a person of the account while the owner lets them (ModuleRegistry.Allowed).
// It is a gk.PersonalCatalog, so the gatekeeper asks about the person at the consent, the token endpoint and every
// call mcpguard lets through; the gatekeeper finds that out by a type assertion on the very value it is given, so
// pass this value itself, never a wrapper.
//
// With a BundleSelector it also serves the bundle, contract.BundleID: one connector for the modules each person put
// in it, which every account and every active person may connect, and which the consent screen describes per person
// (gk.PersonalResources: the person's bundle tools, grouped by module). A nil selector has no bundle: "all" is not
// found, as any id of no module.
func Catalog(reg core.ModuleRegistry, bundle BundleSelector) Resources {
	return catalog{reg: reg, bundle: bundle}
}

// Resources is what Catalog returns: a gk.PersonalCatalog that is a gk.PersonalResources too.
type Resources interface {
	gk.PersonalCatalog
	gk.PersonalResources
}

type catalog struct {
	reg    core.ModuleRegistry
	bundle BundleSelector // nil: no bundle
}

var _ Resources = catalog{}

// BundleName is the bundle's name: the consent screen, the OAuth metadata and the Services card show it.
const BundleName = "Family Hub"

// The bundle as the consent screen and the OAuth metadata describe it.
const (
	bundleDescription = "One connector for the services you put in it on the Services page."
)

// Resource is module id as the consent screen shows it: its manifest's name (the record's when the manifest has
// none), description and tools. A module that is not deployed or does not run is core.ErrNotFound.
func (c catalog) Resource(ctx context.Context, id core.ModuleID) (gk.ResourceInfo, error) {
	if id == contract.BundleID {
		if c.bundle == nil {
			return gk.ResourceInfo{}, fmt.Errorf("modules: no bundle: %w", core.ErrNotFound)
		}
		return gk.ResourceInfo{ID: id, Name: BundleName, Description: bundleDescription}, nil
	}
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
	if id == contract.BundleID {
		return c.bundle != nil, nil
	}
	return c.reg.Enabled(ctx, a, id)
}

// AllowedFor reports whether person p may use module id, apart from whether it is on for p's account (Available):
// ModuleRegistry.Allowed. The token endpoint calls it inside its store transaction, with the transaction's context;
// it only reads.
func (c catalog) AllowedFor(ctx context.Context, p core.Person, id core.ModuleID) (bool, error) {
	if id == contract.BundleID {
		return c.bundle != nil && p.Active(time.Now()), nil
	}
	return c.reg.Allowed(ctx, p, id)
}

// ResourceFor is resource id as person p sees it on the consent screen: for the bundle, the tools of p's bundle now
// (BundleOf, Bundle.ConsentTools: the names the door gives them); for a module, Resource.
func (c catalog) ResourceFor(ctx context.Context, p core.Person, id core.ModuleID) (gk.ResourceInfo, error) {
	info, err := c.Resource(ctx, id)
	if err != nil || id != contract.BundleID {
		return info, err
	}
	b, err := BundleOf(ctx, c.reg, c.bundle, p)
	if err != nil {
		return gk.ResourceInfo{}, err
	}
	info.Tools = b.ConsentTools()
	return info, nil
}
