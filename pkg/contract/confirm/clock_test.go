package confirm

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/devXpro/family-hub/pkg/contract"
)

// TestCheckClock: a confirmation lives within the hub's clock: created_at at most a minute ahead, expires_at at most
// 15 minutes and a minute ahead; the past is for CheckItem and the hub's expiry, not for the clock check.
func TestCheckClock(t *testing.T) {
	now := time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	it := func(created, expires time.Duration) contract.OutboxItem {
		return contract.OutboxItem{CreatedAt: at(created), ExpiresAt: at(expires)}
	}
	for name, tc := range map[string]struct {
		it contract.OutboxItem
		ok bool
	}{
		"now":                         {it(0, 5*time.Minute), true},
		"the longest life from now":   {it(0, 15*time.Minute), true},
		"a minute of skew":            {it(time.Minute, 16*time.Minute), true},
		"already over":                {it(-20*time.Minute, -10*time.Minute), true},
		"created ahead":               {it(time.Minute+time.Second, 6*time.Minute), false},
		"expiring too far ahead":      {it(0, 16*time.Minute+time.Second), false},
		"a year ahead":                {it(365*24*time.Hour, 365*24*time.Hour+time.Minute), false},
		"no expiry":                   {contract.OutboxItem{CreatedAt: at(0)}, false},
		"an unreadable creation time": {contract.OutboxItem{CreatedAt: "soon", ExpiresAt: at(time.Minute)}, false},
	} {
		err := CheckClock(tc.it, now)
		if tc.ok {
			assert.NoError(t, err, name)
		} else {
			assert.Error(t, err, name)
		}
	}
}
