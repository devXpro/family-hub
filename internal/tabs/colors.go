package tabs

import (
	"context"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The people colours of the tabs and forms (docs/CONTRACT.md, "People on a row"): the hub, never the module, sets
// contract.TabPerson.Color and the people options' contract.FormOption.Color from the family's order
// (core.FamilyColors), so every screen agrees. A person who is not in the viewer's family gets none, and the apps fall
// back to contract.PersonColorIndex.

// PeopleLister lists the people of an account; core.PersonStore is one.
type PeopleLister interface {
	ListByAccount(ctx context.Context, a core.AccountID) ([]core.Person, error)
}

// familyColors reads the family's colours once, on the first person it is asked about, so a document without people
// costs no read.
type familyColors struct {
	h      *Handler
	ctx    context.Context //nolint:containedctx // lives for one request
	a      core.AccountID
	loaded bool
	colors map[core.PersonID]int
}

func (h *Handler) colorsOf(ctx context.Context, a core.AccountID) *familyColors {
	return &familyColors{h: h, ctx: ctx, a: a}
}

// of is the colour of the person with id, nil when they are not in the family or the family cannot be read (a colour
// is no reason to fail a tab: the failure is logged, and the apps fall back to the id's colour).
func (f *familyColors) of(id string) *int {
	if !f.loaded {
		f.loaded = true
		if f.h.People != nil {
			people, err := f.h.People.ListByAccount(f.ctx, f.a)
			if err != nil {
				f.h.log.Warn("tabs: cannot list the family for the people colours", zap.Error(err))
			} else {
				f.colors = core.FamilyColors(people)
			}
		}
	}
	c, ok := f.colors[core.PersonID(id)]
	if !ok {
		return nil
	}
	return &c
}

func (f *familyColors) people(list []contract.TabPerson) {
	for i := range list {
		list[i].Color = f.of(list[i].ID)
	}
}

func (f *familyColors) document(doc *contract.TabDocument) {
	if doc == nil {
		return
	}
	for i := range doc.Sections {
		for j := range doc.Sections[i].Rows {
			f.people(doc.Sections[i].Rows[j].People)
		}
	}
}

func (f *familyColors) page(page *contract.TabPage) {
	for i := range page.Blocks {
		f.people(page.Blocks[i].People)
	}
}

func (f *familyColors) options(list []contract.FormOption) {
	for i := range list {
		list[i].Color = f.of(list[i].ID)
	}
}
