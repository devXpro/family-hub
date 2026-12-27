package core

import (
	"cmp"
	"slices"

	"github.com/devXpro/family-hub/pkg/contract"
)

// FamilyColors maps each person of a family to the contract.PeoplePalette index the hub gives them
// (contract.TabPerson.Color, docs/CONTRACT.md, "People on a row"): the people ordered by when they joined
// (Person.CreatedAt), ties broken by id, so the family's creator, who joined first, comes first; the person at
// position i gets contract.FamilyColorIndex(i). people are the account's people as the store lists them, disabled ones
// included, so that the colours of the others do not move when someone is disabled.
func FamilyColors(people []Person) map[PersonID]int {
	sorted := slices.Clone(people)
	slices.SortFunc(sorted, func(a, b Person) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	out := make(map[PersonID]int, len(sorted))
	for i, p := range sorted {
		out[p.ID] = contract.FamilyColorIndex(i)
	}
	return out
}
