package modules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The bundle is one more MCP resource, contract.BundleID ("all", at /mcp/all): one connector that carries the tools
// of every module a person put in it, for an assistant plan that allows a single custom connector. What a person put
// in it is the BundleSelector's to say; this file re-checks it against the registry and names the bundle's tools, for
// the gateway's bundle door and for the consent screen alike: both are built from one Bundle, so the consent never
// shows a tool under a name the door gives another.

// BundleSelector says which modules are in person p's bundle now (package bundle's Selection). The registry
// re-checks every one of them (BundleMembers), so a selector may name a module that stopped or that p lost.
type BundleSelector interface {
	Effective(ctx context.Context, p core.Person) ([]core.ModuleID, error)
}

// BundleMember is one module of a person's bundle, as the registry has it now.
type BundleMember struct {
	Module   core.Module
	Manifest contract.Manifest

	label string // the name the bundle shows (MakeBundle): Name, with the id when another member has that name
}

// Name is the module's name as the bundle shows it: the manifest's, else the record's, else the id, on one line
// (OneLine); in a Bundle, followed by the id in brackets when another module of the bundle has the same name.
func (m BundleMember) Name() string {
	if m.label != "" {
		return m.label
	}
	return OneLine(cmp.Or(m.Manifest.Name, m.Module.Name, string(m.Module.ID)))
}

// Description is the manifest's description as the bundle shows it, on one line (OneLine).
func (m BundleMember) Description() string { return OneLine(m.Manifest.Description) }

// OneLine is s, Clean, as one line of text: every run of white space and line breaks is one space, and none is left
// at either end. A module's name or description put into the bundle's texts cannot start a line there, so it cannot
// open a section or write a rule of its own.
func OneLine(s string) string {
	return strings.Join(strings.FieldsFunc(Clean(s), unicode.IsSpace), " ")
}

// Bundle is a person's bundle now: its members, in the bundle's order, and its tools under their bundle names. The
// door serves, of these tools, the ones each module lists; the consent screen shows them all.
type Bundle struct {
	Members []BundleMember
	Tools   []BundleTool
	// LeftOut is what the bundle leaves out of the members' manifests, and why, for the log.
	LeftOut []LeftOut
}

// BundleTool is one tool of a bundle: Members[Member]'s manifest tool Tool, named Name in the bundle.
type BundleTool struct {
	Member int
	Name   string
	Tool   contract.Tool
}

// LeftOut is a module, or one tool of it (Tool set), that a bundle leaves out, and why.
type LeftOut struct {
	Module core.ModuleID
	Tool   string
	Name   string          // the bundle name the tool would have had
	Reason string          // LeftOutServiceWord, LeftOutNameTaken, LeftOutNameTooLong or LeftOutTooLarge
	Others []core.ModuleID // the other modules of the same service word or bundle name, sorted
}

// Why a bundle leaves something out.
const (
	// LeftOutServiceWord: another module the hub knows has the module's service word.
	LeftOutServiceWord = "service_word"
	// LeftOutNameTaken: another tool, of this module or another one the hub knows, has the same bundle name.
	LeftOutNameTaken = "name_taken"
	// LeftOutNameTooLong: the bundle name is longer than MCP allows.
	LeftOutNameTooLong = "name_too_long"
	// LeftOutTooLarge: the module's definitions, as it lists them or as the bundle would list them, are larger than
	// the bundle takes (the gateway's caps). MakeBundle does not decide it.
	LeftOutTooLarge = "definitions_too_large"
)

// BundleOf returns p's bundle now: BundleMembers, with its tools named by MakeBundle against every module the
// registry knows.
func BundleOf(ctx context.Context, reg core.ModuleRegistry, sel BundleSelector, p core.Person) (Bundle, error) {
	members, err := BundleMembers(ctx, reg, sel, p)
	if err != nil {
		return Bundle{}, err
	}
	if br, ok := reg.(bundleRegistry); ok {
		recs, err := br.bundleRecords(ctx)
		if err != nil {
			return Bundle{}, err
		}
		return MakeBundle(members, recs.known), nil
	}
	all, err := reg.List(ctx)
	if err != nil {
		return Bundle{}, fmt.Errorf("modules: list the modules of the bundle: %w", err)
	}
	return MakeBundle(members, knownNames(all)), nil
}

// knownNames are namesOf every module of all that has a manifest.
func knownNames(all []core.Module) []contract.Manifest {
	known := make([]contract.Manifest, 0, len(all))
	for _, m := range all {
		if man, ok := namesOf(m); ok {
			known = append(known, man)
		}
	}
	return known
}

// bundleRegistry is a registry that keeps in memory what the bundle reads of the modules (Service): BundleOf and
// BundleMembers read it there instead of the store, where every module record carries its manifest and its icon.
type bundleRegistry interface {
	bundleRecords(ctx context.Context) (*bundleRecords, error)
	// mayIn is ModuleRegistry.May of the record m, which the bundle read already.
	mayIn(ctx context.Context, p core.Person, m core.Module) (bool, error)
}

// bundleRecords are the module records as the bundle reads them: each record and its manifest without the manifest's
// bytes and the icon, the names of every module (namesOf), and the modules whose manifest cannot be read.
type bundleRecords struct {
	byID  map[core.ModuleID]BundleMember
	bad   map[core.ModuleID]error
	known []contract.Manifest
}

// readBundleRecords builds bundleRecords of all.
func readBundleRecords(all []core.Module) *bundleRecords {
	r := &bundleRecords{byID: make(map[core.ModuleID]BundleMember, len(all)), bad: map[core.ModuleID]error{},
		known: knownNames(all)}
	for _, m := range all {
		man, err := ManifestOf(m)
		if err != nil {
			r.bad[m.ID] = err
			continue
		}
		man.Icon, m.Manifest = nil, nil
		r.byID[m.ID] = BundleMember{Module: m, Manifest: man}
	}
	return r
}

// get is the record of id as reg.Get has it, from recs when the registry keeps them.
func (r *bundleRecords) get(id core.ModuleID) (core.Module, contract.Manifest, error) {
	if err := r.bad[id]; err != nil {
		return core.Module{}, contract.Manifest{}, err
	}
	m, ok := r.byID[id]
	if !ok {
		return core.Module{}, contract.Manifest{}, fmt.Errorf("modules: get %s: %w", id, core.ErrNotFound)
	}
	return m.Module, m.Manifest, nil
}

// namesOf is what MakeBundle reads of module m's manifest, its id, namespace and tool names, without the rest (an
// icon is up to 128 KiB): every bundle request reads every module's.
func namesOf(m core.Module) (contract.Manifest, bool) {
	var man struct {
		ID        string `json:"id"`
		Namespace string `json:"namespace"`
		Tools     []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if json.Unmarshal(m.Manifest, &man) != nil || man.ID == "" {
		return contract.Manifest{}, false
	}
	out := contract.Manifest{ID: man.ID, Namespace: man.Namespace, Tools: make([]contract.Tool, len(man.Tools))}
	for i, t := range man.Tools {
		out.Tools[i].Name = t.Name
	}
	return out, true
}

// BundleMembers returns the modules of p's bundle that run and that p may use now (ModuleRegistry.May): sel's
// modules, re-checked one by one (a registry that keeps the records in memory, Service, without their icons), each
// once, ordered by when their running version was deployed, the earlier first,
// then by id. That order is the bundle's: it lists the modules in the merged instructions. A module the registry no
// longer knows is left out; any other failure is an error.
func BundleMembers(ctx context.Context, reg core.ModuleRegistry, sel BundleSelector, p core.Person) ([]BundleMember,
	error) {
	ids, err := sel.Effective(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("modules: the bundle of %s: %w", p.ID, err)
	}
	get := reg.Get
	may := func(ctx context.Context, p core.Person, m core.Module) (bool, error) { return reg.May(ctx, p, m.ID) }
	if br, ok := reg.(bundleRegistry); ok {
		recs, err := br.bundleRecords(ctx)
		if err != nil {
			return nil, err
		}
		get = func(_ context.Context, id core.ModuleID) (core.Module, contract.Manifest, error) { return recs.get(id) }
		may = br.mayIn
	}
	var out []BundleMember
	seen := map[core.ModuleID]bool{}
	for _, id := range ids {
		if seen[id] || id == contract.BundleID {
			continue
		}
		seen[id] = true
		m, man, err := get(ctx, id)
		switch {
		case errors.Is(err, core.ErrNotFound):
			continue
		case err != nil:
			return nil, fmt.Errorf("modules: %s of the bundle: %w", id, err)
		case m.State != core.ModuleRunning:
			continue
		}
		ok, err := may(ctx, p, m)
		switch {
		case err != nil:
			return nil, fmt.Errorf("modules: access to %s of the bundle: %w", id, err)
		case !ok:
			continue
		}
		out = append(out, BundleMember{Module: m, Manifest: man})
	}
	slices.SortStableFunc(out, func(a, b BundleMember) int {
		return cmp.Or(a.Module.DeployedAt.Compare(b.Module.DeployedAt), cmp.Compare(a.Module.ID, b.Module.ID))
	})
	return out, nil
}

// MakeBundle names the tools of members, which are in the bundle's order, against known, the manifests of every
// module the hub knows, in any state (the members' own manifests count too). No order, deploy time or tick decides
// between two modules, so no update can move a name from one module to another:
//   - a module whose service word (contract.Manifest.ServiceWord) another known module has is left out whole, and so
//     is that other one wherever it is a member;
//   - a tool whose bundle name (contract.Manifest.BundleName) another tool has, of this module or of another known
//     one, is left out, and so is that other tool;
//   - a tool whose bundle name is longer than MCP allows is left out.
//
// Two members with the same name, or names a reader could take for each other (Skeleton), are shown with their id:
// "Photos (photos)", "Photos (evil)".
func MakeBundle(members []BundleMember, known []contract.Manifest) Bundle {
	mans := map[string]contract.Manifest{}
	for _, m := range known {
		mans[m.ID] = m
	}
	for _, m := range members {
		mans[m.Manifest.ID] = m.Manifest
	}
	words := map[string][]core.ModuleID{} // service word -> the modules that have it
	for id, m := range mans {
		words[m.ServiceWord()] = append(words[m.ServiceWord()], core.ModuleID(id))
	}
	type claim struct {
		module core.ModuleID
		tool   string
	}
	names := map[string][]claim{} // bundle name -> the tools that would have it
	for id, m := range mans {
		if len(words[m.ServiceWord()]) > 1 {
			continue // left out whole: its names are nobody's
		}
		for _, t := range m.Tools {
			if n := m.BundleName(t.Name); len(n) <= contract.MaxToolNameBytes {
				names[n] = append(names[n], claim{module: core.ModuleID(id), tool: t.Name})
			}
		}
	}
	others := func(ids []core.ModuleID, self core.ModuleID) []core.ModuleID {
		out := []core.ModuleID{}
		for _, id := range ids {
			if id != self && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		slices.Sort(out)
		return out
	}

	b := Bundle{Members: slices.Clone(members)}
	byName := map[string]int{} // by the names' Skeleton: two names a reader could take for each other are one
	for _, m := range members {
		byName[Skeleton(m.Name())]++
	}
	for i, m := range b.Members {
		name := m.Name()
		if byName[Skeleton(name)] > 1 {
			b.Members[i].label = name + " (" + string(m.Module.ID) + ")"
		}
		man := m.Manifest
		if ids := words[man.ServiceWord()]; len(ids) > 1 {
			b.LeftOut = append(b.LeftOut, LeftOut{Module: m.Module.ID, Reason: LeftOutServiceWord,
				Others: others(ids, m.Module.ID)})
			continue
		}
		for _, t := range man.Tools {
			n := man.BundleName(t.Name)
			switch claims := names[n]; {
			case len(n) > contract.MaxToolNameBytes:
				b.LeftOut = append(b.LeftOut, LeftOut{Module: m.Module.ID, Tool: t.Name, Name: n,
					Reason: LeftOutNameTooLong})
			case len(claims) > 1:
				ids := make([]core.ModuleID, len(claims))
				for k, c := range claims {
					ids[k] = c.module
				}
				b.LeftOut = append(b.LeftOut, LeftOut{Module: m.Module.ID, Tool: t.Name, Name: n,
					Reason: LeftOutNameTaken, Others: others(ids, m.Module.ID)})
			default:
				b.Tools = append(b.Tools, BundleTool{Member: i, Name: n, Tool: t})
			}
		}
	}
	return b
}

// ConsentTools are the tools of b as the consent screen of the bundle lists them: each under its bundle name, its
// title (OneLine: a manifest's title is module text, as the bundle lists it), its access and, as its group, its
// module's name in the bundle, which is unique to the module.
func (b Bundle) ConsentTools() []gk.ToolInfo {
	var out []gk.ToolInfo
	for _, t := range b.Tools {
		out = append(out, gk.ToolInfo{Name: t.Name, Title: cmp.Or(OneLine(t.Tool.Title), t.Tool.Name),
			Access: t.Tool.Access, Group: b.Members[t.Member].Name()})
	}
	return out
}
