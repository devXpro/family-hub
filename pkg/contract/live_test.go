package contract

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The wire shapes of the optional live messages (docs/CONTRACT.md, "Live sessions"): paste, navigate and reload of the
// viewer, tap and notice of the module.
func TestLiveInputMessagesWire(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{LivePaste{T: LiveMsgPaste, Text: "a\nб", Part: 1, Parts: 1}, `{"t":"paste","text":"a\nб","part":1,"parts":1}`},
		{LivePaste{T: LiveMsgPaste, Text: "б", Part: 2, Parts: 7}, `{"t":"paste","text":"б","part":2,"parts":7}`},
		{LiveNavigate{T: LiveMsgNavigate, URL: "https://4pda.to/"}, `{"t":"navigate","url":"https://4pda.to/"}`},
		{LiveReload{T: LiveMsgReload}, `{"t":"reload"}`},
		{LiveTap{T: LiveMsgTap, X: 0.42, Y: 0.31, By: LiveTapByAgent}, `{"t":"tap","x":0.42,"y":0.31,"by":"agent"}`},
		{LiveNotice{T: LiveMsgNotice, Code: LiveNoticePastePartial, N: 150, Of: 3000}, `{"t":"notice","code":"paste_partial","n":150,"of":3000}`},
		{LiveNotice{T: LiveMsgNotice, Code: LiveNoticeAddressRefused}, `{"t":"notice","code":"address_refused"}`},
		{LiveNotice{T: LiveMsgNotice, Code: LiveNoticeNothingFocused}, `{"t":"notice","code":"nothing_focused"}`},
		{LiveNotice{T: LiveMsgNotice, Code: LiveNoticeNavigateFailed}, `{"t":"notice","code":"navigate_failed"}`},
		{LiveNotice{T: LiveMsgNotice, Code: LiveNoticePasteDone, N: 7, Of: 7}, `{"t":"notice","code":"paste_done","n":7,"of":7}`},
	} {
		b, err := json.Marshal(c.v)
		require.NoError(t, err)
		assert.JSONEq(t, c.want, string(b))
	}
	assert.Equal(t, 20000, LivePasteMax)
	// A part of LivePastePartBytes of plain text fits a message with room to spare.
	part, err := json.Marshal(LivePaste{T: LiveMsgPaste, Text: strings.Repeat("ж", LivePastePartBytes/2), Part: 99, Parts: 99})
	require.NoError(t, err)
	assert.Less(t, len(part), LiveMaxText)
}
