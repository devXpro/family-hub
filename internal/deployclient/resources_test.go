package deployclient

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
)

func answer(f *fakeDeployer, status int, body string) {
	f.mu.Lock()
	f.status, f.answer = status, body
	f.mu.Unlock()
}

func TestResources(t *testing.T) {
	c, f := serve(t)
	answer(f, http.StatusOK, `{"sampled_at":"2026-12-25T05:30:12Z","interval_s":2,`+
		`"host":{"cpus":4,"mem_total":8326922240,"mem_used":3650722201,"cpu":14.3},`+
		`"containers":[{"name":"fh-mod-browser.w-7f3a","group":"module","module":"browser","role":"worker",`+
		`"worker":"w-7f3a","mem":1631584256,"mem_cache":12582912,"mem_limit":2147483648,"cpu":10.5,`+
		`"started_at":"2026-12-25T05:18:00Z","peak_mem_1h":1793000000,"peak_cpu_1h":34.6,`+
		`"history":{"step_s":10,"mem":[0,120000000],"cpu":[0,22.5]}}]}`)

	r, err := c.Resources(t.Context(), false, false)
	require.NoError(t, err)
	assert.Equal(t, "GET", f.last().method)
	assert.Equal(t, "/v1/resources", f.last().target)
	assert.Equal(t, "/v1/resources", f.last().claims["htu"])
	assert.Equal(t, 2, r.IntervalS)
	assert.Equal(t, 4, r.Host.CPUs)
	assert.Equal(t, uint64(3650722201), r.Host.MemUsed)
	require.Len(t, r.Containers, 1)
	ct := r.Containers[0]
	assert.Equal(t, deployapi.RoleWorker, ct.Role)
	assert.Equal(t, "w-7f3a", ct.Worker)
	assert.Equal(t, uint64(12582912), ct.MemCache)
	assert.Equal(t, time.Date(2026, 12, 25, 5, 18, 0, 0, time.UTC), ct.StartedAt)
	require.NotNil(t, ct.History)
	assert.Equal(t, []float64{0, 22.5}, ct.History.CPU)

	_, err = c.Resources(t.Context(), true, false)
	require.NoError(t, err)
	assert.Equal(t, "/v1/resources?history=1", f.last().target)
	assert.Equal(t, "/v1/resources?history=1", f.last().claims["htu"], "the query is signed")

	_, err = c.Resources(t.Context(), false, true)
	require.NoError(t, err)
	assert.Equal(t, "/v1/resources?watch=1", f.last().target)
	_, err = c.Resources(t.Context(), true, true)
	require.NoError(t, err)
	assert.Equal(t, "/v1/resources?history=1&watch=1", f.last().target)
	assert.Equal(t, "/v1/resources?history=1&watch=1", f.last().claims["htu"])
}

func TestDisk(t *testing.T) {
	c, f := serve(t)
	answer(f, http.StatusOK, `{"measured_at":"2026-12-25T05:25:00Z",`+
		`"disk":{"total":78112698368,"used":47590903808,"free":26532405248,"reserved":3989389312},`+
		`"kinds":{"build_cache":20990000000,"images":19740000000,"data":2780000000,"files":480000000},`+
		`"modules":[{"module":"librus","image":2506000000,"image_versions":2,"db":497497949,"files":0}],`+
		`"core":[{"item":"build_cache","bytes":13310000000}],`+
		`"reclaimable":{"total":18900000000,"items":[{"item":"images_dangling","bytes":5590000000}]}}`)
	d, err := c.Disk(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "GET", f.last().method)
	assert.Equal(t, "/v1/resources/disk", f.last().target)
	assert.Equal(t, uint64(3989389312), d.Disk.Reserved)
	assert.Equal(t, uint64(480000000), d.Kinds.Files)
	require.Len(t, d.Modules, 1)
	assert.Equal(t, 2, d.Modules[0].ImageVersions)
	assert.Equal(t, deployapi.ItemImagesDangling, d.Reclaimable.Items[0].Item)
}

func TestCleanDisk(t *testing.T) {
	c, f := serve(t)
	answer(f, http.StatusAccepted, `{"id":"job_c","kind":"clean","state":"running"}`)
	j, err := c.CleanDisk(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "POST", f.last().method)
	assert.Equal(t, "/v1/disk/clean", f.last().target)
	assert.Empty(t, f.last().body)
	assert.Equal(t, "job_c", j.ID)

	answer(f, http.StatusConflict, `{"error":"busy","message":"a job runs"}`)
	_, err = c.CleanDisk(t.Context())
	require.ErrorIs(t, err, core.ErrConflict)
	var de *Error
	require.ErrorAs(t, err, &de)
	assert.Equal(t, "busy", de.Code)
}
