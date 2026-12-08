package jobs

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// TestIconTravelsWithTheVersion: the icon.png a deploy read is part of the version's manifest, in the module info,
// across a rollback and in state.json across a restart; a bad icon is a warning and the module deploys without one.
func TestIconTravelsWithTheVersion(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.SetNRGBA(x, y, color.NRGBA{R: 0x0a, G: 0x84, B: 0xff, A: 0xff})
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, img))
	icon := b.Bytes()
	require.NoError(t, contract.ValidateIcon(icon))

	h := newHarness(t)
	r := h.open()
	h.fetch.files = map[string]string{contract.IconFile: string(icon)}
	j := h.deploy(c1, nil)
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	assert.NotContains(t, j.LogTail, "icon.invalid")
	info, err := r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, icon, info.Manifest.Icon)

	h.fetch.files = map[string]string{contract.IconFile: "not a png"}
	j = h.deploy(c2, nil)
	require.Equal(t, deployapi.JobSucceeded, j.State, "a bad icon never stops a deploy: %s", j.LogTail)
	assert.Contains(t, j.LogTail, "warning icon.invalid: icon: not a PNG")
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Nil(t, info.Manifest.Icon)

	j = h.run(r.Rollback("hello"))
	require.Equal(t, deployapi.JobSucceeded, j.State, j.LogTail)
	info, err = r.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, c1, info.Commit)
	assert.Equal(t, icon, info.Manifest.Icon, "the rollback brings the version's icon back")

	require.NoError(t, r.Close(t.Context()))
	h.rt, h.builder = newFakeRuntime(), &fakeBuilder{}
	r2 := h.open()
	require.Equal(t, deployapi.JobSucceeded, h.wait().State)
	info, err = r2.Module("hello")
	require.NoError(t, err)
	assert.Equal(t, icon, info.Manifest.Icon, "state.json keeps the icon")
}
