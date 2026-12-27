package gateway

import (
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestViewCacheForgetsABuildThatPanicked: a build of a bundle server that panics leaves no entry in flight behind, so
// the request that waited for it, and the next one, build the server again instead of waiting on it for ever.
func TestViewCacheForgetsABuildThatPanicked(t *testing.T) {
	c := newViewCache(4)
	k, holder := viewKey{1}, viewHolder{account: "acc_a", person: "per_alice", client: "claude"}
	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	building := make(chan struct{})
	waited := make(chan *mcp.Server, 1)
	go func() {
		<-building
		waited <- c.get(k, holder, func() *mcp.Server { return srv })
	}()
	require.Panics(t, func() {
		c.get(k, holder, func() *mcp.Server {
			close(building)
			time.Sleep(50 * time.Millisecond) // the other request waits for this build
			panic("a build that fails")
		})
	})
	assert.Same(t, srv, wait(t, waited, "the waiting request"), "it built the server itself")
	assert.Same(t, srv, c.get(k, holder, func() *mcp.Server { panic("kept: not built again") }))
	assert.Equal(t, 1, c.len())
}
