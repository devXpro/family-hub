package notify

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

func TestOpenConfirm(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	started := e.clk.now() // the request starts; the module writes, the hub takes it
	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))
	const short = 50 * time.Millisecond

	got, err := e.svc.OpenConfirm(ctx, vault, accA, alice, "c1", started, short)
	require.NoError(t, err)
	assert.Empty(t, got, "taken but not admitted yet: its devices are not chosen")

	e.deliver(ids[0])
	got, err = e.svc.OpenConfirm(ctx, vault, accA, alice, "c1", started, short)
	require.NoError(t, err)
	assert.Equal(t, ids[0], got, "the hub's id of the open confirmation")

	for name, try := range map[string]func() (string, error){
		"another person": func() (string, error) { return e.svc.OpenConfirm(ctx, vault, accA, bella, "c1", started, short) },
		"another account": func() (string, error) {
			return e.svc.OpenConfirm(ctx, vault, accB, alice, "c1", started, short)
		},
		"another module": func() (string, error) {
			return e.svc.OpenConfirm(ctx, "notes", accA, alice, "c1", started, short)
		},
		"another item": func() (string, error) { return e.svc.OpenConfirm(ctx, vault, accA, alice, "c2", started, short) },
		"taken before the request started": func() (string, error) {
			return e.svc.OpenConfirm(ctx, vault, accA, alice, "c1", started.Add(time.Millisecond), short)
		},
	} {
		got, err := try()
		require.NoError(t, err, name)
		assert.Empty(t, got, name)
	}

	// An alert of the same id is no confirmation.
	e.takeVault(e.item("a1", contract.NotifyAlert, alice))
	got, err = e.svc.OpenConfirm(ctx, vault, accA, alice, "a1", started, short)
	require.NoError(t, err)
	assert.Empty(t, got)

	// Past its expiry it is not open any more.
	e.clk.add(3 * time.Minute)
	got, err = e.svc.OpenConfirm(ctx, vault, accA, alice, "c1", started, short)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// TestOpenConfirmEnded: a confirmation that was decided, or ended otherwise, is not open.
func TestOpenConfirmEnded(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	started := e.clk.now()
	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))
	it := e.deliver(ids[0])
	require.True(t, it.Confirm.Admitted)
	e.svc.finish(&it, Result{State: contract.ResultDenied}, e.clk.now())
	require.NoError(t, e.st.UpdateItem(ctx, it))
	got, err := e.svc.OpenConfirm(ctx, vault, accA, alice, "c1", started, 50*time.Millisecond)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// TestOpenConfirmWaits: a confirmation the outbox loop takes while OpenConfirm waits is found.
func TestOpenConfirmWaits(t *testing.T) {
	e := newConfirmEnv(t)
	k := newPhone(t, "dAlice-iPhone-000001")
	e.keyed(k, alice)
	started := e.clk.now()
	done := make(chan string, 1)
	go func() {
		got, err := e.svc.OpenConfirm(ctx, vault, accA, alice, "c1", started, 3*time.Second)
		assert.NoError(t, err)
		done <- got
	}()
	time.Sleep(150 * time.Millisecond) //nolint:forbidigo // let it read the store once before the item arrives
	ids := e.takeVault(e.confirmItem("c1", alice, contract.RequiresDevice))
	e.deliver(ids[0])
	select {
	case got := <-done:
		assert.Equal(t, ids[0], got)
	case <-time.After(5 * time.Second):
		t.Fatal("OpenConfirm did not return")
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err := e.svc.OpenConfirm(cctx, vault, accA, alice, "c9", started, time.Second)
	require.ErrorIs(t, err, context.Canceled)
}
