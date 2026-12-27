package core

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestFamilyColors(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	// Nine people, listed out of order: the creator joined first; per_c and per_b joined at the same instant.
	people := []Person{
		{ID: "per_i", CreatedAt: at(8)},
		{ID: "per_c", CreatedAt: at(2)},
		{ID: "per_a", CreatedAt: at(0)},
		{ID: "per_h", CreatedAt: at(7)},
		{ID: "per_b", CreatedAt: at(2)},
		{ID: "per_e", CreatedAt: at(4)},
		{ID: "per_d", CreatedAt: at(3)},
		{ID: "per_g", CreatedAt: at(6), DisabledAt: new(at(9))},
		{ID: "per_f", CreatedAt: at(5)},
	}
	got := FamilyColors(people)
	assert.Equal(t, map[PersonID]int{
		"per_a": 1, // purple: the creator
		"per_b": 4, // teal: the tie goes to the smaller id
		"per_c": 2, // orange
		"per_d": 3, // pink
		"per_e": 5, // green
		"per_f": 0, // blue
		"per_g": 6, // indigo: disabled, still in the order
		"per_h": 7, // brown
		"per_i": 1, // the ninth wraps around to purple
	}, got)
	_, ok := got["per_x"]
	assert.False(t, ok, "a person who is not in the family has no colour")
	assert.Empty(t, FamilyColors(nil))
}
