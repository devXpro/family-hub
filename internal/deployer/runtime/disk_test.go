package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/build"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/volume"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployapi"
	fhbuild "github.com/devXpro/family-hub/internal/deployer/build"
)

const (
	commitCur  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitPrev = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	commitOld  = "cccccccccccccccccccccccccccccccccccccccc"
	mib        = int64(1 << 20)
)

func digestOf(ref string) string { _, d, _ := strings.Cut(ref, "@"); return d }

// diskHub lays out a hub as production has it: the compose services with their rollback images and older ones,
// the deployer's helper images, the databases' and the builder's images, two modules with current, previous and
// older versions, dangling leftovers, and what is not the hub's. It returns the ids the clean job must remove.
func (e *resEnv) diskHub(t *testing.T) (removed []string) {
	t.Helper()
	img := func(id string, created, size, shared int64, tags []string, labels map[string]string, digests ...string) {
		e.d.addDiskImage(image.Summary{ID: "sha256:" + id, Created: created, Size: size * mib, SharedSize: shared * mib,
			RepoTags: tags, Labels: labels, RepoDigests: digests, Containers: -1})
	}
	compose := func(svc string) map[string]string {
		return map[string]string{labelCompose: "family-hub", labelService: svc}
	}
	lib := map[string]string{LabelModule: "librus"}
	kin := map[string]string{LabelModule: "kindergarten"}

	// The compose services, each running its newest image.
	e.d.addContainer("fh-hub", compose("hub"))
	e.d.runFrom("fh-hub", "family-hub/hub:local", "sha256:hub-new")
	e.d.addContainer("fh-deployer", compose("deployer"))
	e.d.runFrom("fh-deployer", "family-hub/deployer:local", "sha256:dep-new")
	e.d.addContainer("fh-mongo", compose("mongo"))
	e.d.runFrom("fh-mongo", MongoImage, "sha256:mongo")
	img("hub-new", 500, 60, 10, []string{"family-hub/hub:local"}, compose("hub"))
	img("hub-pre-3", 300, 60, 10, []string{"family-hub/hub:pre-1.19.0"}, compose("hub")) // the rollback
	img("hub-pre-2", 200, 60, 10, []string{"family-hub/hub:pre-1.18.0", "family-hub/hub:pre-1.18.1"}, compose("hub"))
	img("hub-pre-1", 100, 60, 10, []string{"family-hub/hub:pre-1.17.0"}, compose("hub"))
	img("dep-new", 500, 90, 10, []string{"family-hub/deployer:local"}, compose("deployer"))
	img("dep-pre", 300, 90, 10, []string{"family-hub/deployer:pre-1.19.0"}, compose("deployer")) // the rollback
	img("dep-old", 100, 90, 10, []string{"family-hub/deployer:pre-1.18.0"}, compose("deployer"))
	img("mongo", 50, 800, 0, nil, nil, "mongo@"+digestOf(MongoImage))

	// The deployer's helper images, the databases' and the builder's: no container runs them now.
	e.h.self = self{ID: "self", Image: "sha256:self-image"} // the deployer's own image: its tag moved on since
	e.h.cfg.FirewallImage, e.h.cfg.Tunnels.Image = "fh-firewall:dev", "fh-tunnel:dev"
	img("self-image", 50, 90, 10, nil, nil)
	img("firewall", 50, 20, 0, []string{"fh-firewall:dev"}, nil)
	img("tunnel", 50, 20, 0, []string{"fh-tunnel:dev"}, nil)
	img("postgres", 50, 300, 0, nil, nil, "postgres@"+digestOf(PostgresImage))
	img("buildkit", 50, 200, 0, []string{"moby/buildkit:v0.35.1"}, nil, "moby/buildkit@"+digestOf(fhbuild.DefaultBuildKitImage))

	// librus runs its current version; kindergarten is stopped: its current and previous run nowhere.
	e.d.addContainer("fh-mod-librus", map[string]string{LabelStack: "s1", LabelModule: "librus", LabelRole: RoleMain})
	e.d.runFrom("fh-mod-librus", fhbuild.Tag("librus", commitCur), "sha256:lib-cur")
	img("lib-cur", 400, 1000, 0, []string{fhbuild.Tag("librus", commitCur)}, lib)
	img("lib-prev", 300, 1000, 0, []string{fhbuild.Tag("librus", commitPrev)}, lib)
	img("lib-old", 200, 1000, 0, []string{fhbuild.Tag("librus", commitOld)}, lib)
	img("kin-cur", 400, 1900, 0, []string{fhbuild.Tag("kindergarten", commitCur)}, kin)
	img("kin-prev", 300, 1900, 0, []string{fhbuild.Tag("kindergarten", commitPrev)}, kin)
	img("kin-stage", 350, 1900, 0, []string{fhbuild.Tag("kindergarten", commitOld) + "-job_x"}, kin)
	e.s.SetModules(func() map[string][]string {
		return map[string][]string{
			"librus":       {fhbuild.Tag("librus", commitCur), fhbuild.Tag("librus", commitPrev)},
			"kindergarten": {fhbuild.Tag("kindergarten", commitCur), fhbuild.Tag("kindergarten", commitPrev)},
		}
	})

	// Leftovers of a module's builds; and an untagged image a stopped container still holds.
	img("dangle-1", 10, 700, 100, nil, lib)
	img("dangle-2", 10, 500, 0, []string{"<none>:<none>"}, lib)
	img("held", 10, 50, 0, nil, nil)
	e.d.addContainer("fh-mod-librus_job", map[string]string{LabelStack: "s1", LabelModule: "librus", LabelRole: RoleProcess})
	e.d.runFrom("fh-mod-librus_job", "sha256:held", "sha256:held")
	e.d.exit("fh-mod-librus_job", 0)

	// Not the hub's: another project's images and buildx's spare BuildKit.
	e.d.addContainer("pushrelay", map[string]string{labelCompose: "pushrelay", labelService: "relay"})
	e.d.runFrom("pushrelay", "pushrelay:local", "sha256:push")
	img("push", 50, 30, 0, []string{"pushrelay:local"}, map[string]string{labelCompose: "pushrelay", labelService: "relay"})
	img("push-old", 40, 30, 0, []string{"pushrelay:old"}, map[string]string{labelCompose: "pushrelay", labelService: "relay"})
	img("buildx", 40, 200, 0, []string{"moby/buildkit:buildx-stable-1"}, nil)

	r := e.d.res()
	r.buildCache = []build.CacheRecord{
		{ID: "a", Size: 10 * mib}, {ID: "b", Size: 5 * mib, InUse: true}, {ID: "c", Size: 3 * mib, Shared: true},
	}
	r.volumes = []volume.Volume{
		{Name: "fh-modules-state", UsageData: &volume.UsageData{Size: 7 * mib}},
		{Name: "other", UsageData: &volume.UsageData{Size: 99 * mib}},
	}
	return []string{"sha256:dangle-1", "sha256:dangle-2", "sha256:dep-old", "sha256:hub-pre-1", "sha256:hub-pre-2",
		"sha256:kin-stage", "sha256:lib-old"}
}

func item(list []deployapi.DiskItem, name string) uint64 {
	for _, it := range list {
		if it.Item == name {
			return it.Bytes
		}
	}
	return 0
}

func TestDiskAttributesAndReclaimable(t *testing.T) {
	e := newResEnv(t)
	e.diskHub(t)
	writeFile(t, filepath.Join(e.stack, "data", "modules", "librus", "db", "wiredTiger"), 64<<10)
	writeFile(t, filepath.Join(e.stack, "data", "modules", "librus", "data", "f"), 16<<10)
	writeFile(t, filepath.Join(e.stack, "data", "mongo", "collection"), 32<<10)
	writeFile(t, filepath.Join(e.stack, "src.v1.19.0", "go.mod"), 8<<10)

	d, err := e.disk(t)
	require.NoError(t, err)
	assert.Equal(t, uint64(100<<30), d.Disk.Total)
	u := uint64(mib)

	// What the clean job would remove: own layers only.
	assert.Equal(t, []deployapi.DiskItem{
		{Item: deployapi.ItemBuildCache, Bytes: 10 * u},
		{Item: deployapi.ItemImagesDangling, Bytes: (600 + 500) * u},
		{Item: deployapi.ItemImagesStackOld, Bytes: (50 + 50 + 80) * u},
		{Item: deployapi.ItemImagesModulesOld, Bytes: (1000 + 1900) * u},
	}, d.Reclaimable.Items)
	assert.Equal(t, (10+1100+180+2900)*u, d.Reclaimable.Total)

	// The core: kept images count their shared part once.
	assert.Equal(t, 15*u, item(d.Core, deployapi.ItemBuildCache), "shared records are counted where they are shared")
	assert.Equal(t, 7*u, item(d.Core, deployapi.ItemBuilderCache))
	assert.Equal(t, (50+50+80+80+800+80+20+20+10)*u, item(d.Core, deployapi.ItemImagesStack),
		"the services' images in use, their rollbacks and the deployer's helpers")
	assert.Equal(t, 300*u, item(d.Core, deployapi.ItemImagesDB))
	assert.Equal(t, 200*u, item(d.Core, deployapi.ItemImagesBuilder))
	assert.Equal(t, item(d.Reclaimable.Items, deployapi.ItemImagesStackOld), item(d.Core, deployapi.ItemImagesStackOld))
	assert.Positive(t, item(d.Core, deployapi.ItemDataHub))
	assert.Positive(t, item(d.Core, deployapi.ItemFiles))

	// The modules: current and previous, their database and files.
	require.Len(t, d.Modules, 2)
	kin, lib := d.Modules[0], d.Modules[1]
	assert.Equal(t, deployapi.ModuleDisk{Module: "kindergarten", Image: 3800 * u, ImageVersions: 2}, kin)
	assert.Equal(t, "librus", lib.Module)
	assert.Equal(t, 2000*u, lib.Image)
	assert.Equal(t, 2, lib.ImageVersions)
	assert.GreaterOrEqual(t, lib.DB, uint64(64<<10))
	assert.GreaterOrEqual(t, lib.Files, uint64(16<<10))

	var images uint64
	for _, it := range d.Core {
		if strings.HasPrefix(it.Item, "images_") {
			images += it.Bytes
		}
	}
	assert.Equal(t, images+kin.Image+lib.Image, d.Kinds.Images, "the push relay's and buildx's images are not the hub's")
	assert.Equal(t, 22*u, d.Kinds.BuildCache)
	assert.Equal(t, item(d.Core, deployapi.ItemDataHub)+lib.DB+lib.Files, d.Kinds.Data)
	assert.Equal(t, item(d.Core, deployapi.ItemFiles), d.Kinds.Files)
	assert.Empty(t, d.Clean.Job)
	assert.Nil(t, d.Clean.Last)
}

// The clean job removes exactly what the disk called reclaimable: the rollback images (each compose service's newest
// unused one, each module's current and previous), the deployer's helper images, the databases' and the builder's
// images, an image a stopped container holds and every image that is not the hub's survive.
func TestCleanKeepsEveryRollback(t *testing.T) {
	e := newResEnv(t)
	removed := e.diskHub(t)
	before, err := e.disk(t)
	require.NoError(t, err)
	all := e.d.diskImageIDs()

	var log bytes.Buffer
	detail, err := e.s.CleanDisk(t.Context(), "job_aaaaaaaaaaaaaaaa", &log)
	require.NoError(t, err)

	survivors := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return slices.Contains(removed, id) })
	assert.Equal(t, survivors, e.d.diskImageIDs())
	for _, keep := range []string{"sha256:hub-pre-3", "sha256:dep-pre", "sha256:lib-prev", "sha256:kin-cur",
		"sha256:kin-prev", "sha256:self-image", "sha256:firewall", "sha256:tunnel", "sha256:postgres", "sha256:buildkit",
		"sha256:held", "sha256:push-old", "sha256:buildx"} {
		assert.Contains(t, survivors, keep)
	}
	for _, c := range e.d.Calls() {
		if ref, ok := strings.CutPrefix(c, "rmi "); ok {
			assert.NotContains(t, []string{"sha256:held"}, ref, "Docker's own refusal is never needed for what is planned")
		}
	}
	assert.Contains(t, e.d.Calls(), "builder prune all=true")
	assert.Equal(t, []string{"b"}, buildCacheIDs(e.d), "only the record a build uses stays")

	after, err := e.disk(t)
	require.NoError(t, err)
	require.NotNil(t, after.Clean.Last)
	assert.Equal(t, before.Reclaimable.Total, after.Clean.Last.Freed, "it frees what it said it would")
	assert.Equal(t, before.Reclaimable.Items, after.Clean.Last.Items)
	assert.Equal(t, e.clk.now(), after.Clean.Last.At)
	assert.Zero(t, after.Reclaimable.Total, "measured again: nothing left to free")
	assert.Empty(t, after.Clean.Job)
	assert.Contains(t, detail, "freed 4.1 GB")
	assert.Contains(t, log.String(), "old images of the hub's services: removed 3 of 3 images")
	assert.Contains(t, log.String(), "Docker's build cache of the whole server: removed 2 records, 10.0 MB")
}

// foreignImages adds what shares the server with the hub and is not its: a second compose project with its
// leftovers, untagged images without the hub's labels, another mongo and a caddy no container uses, a module image of
// a module this deployer has no record of, and an image of the hub's repository built by hand, without its labels.
func (e *resEnv) foreignImages() []string {
	img := func(id string, created int64, tags []string, labels map[string]string) {
		e.d.addDiskImage(image.Summary{ID: "sha256:" + id, Created: created, Size: 100 * mib, RepoTags: tags,
			Labels: labels, Containers: -1})
	}
	other := func(svc string) map[string]string { return map[string]string{labelCompose: "other", labelService: svc} }
	e.d.addContainer("other-web", other("web"))
	e.d.runFrom("other-web", "other/web:2", "sha256:other-web-2")
	img("other-web-2", 30, []string{"other/web:2"}, other("web"))
	img("other-web-1", 20, []string{"other/web:1"}, other("web"))
	img("other-web-0", 10, nil, other("web"))
	img("other-web-x", 5, nil, other("web"))
	img("loose-1", 10, nil, nil)
	img("loose-2", 10, []string{"<none>:<none>"}, map[string]string{"maintainer": "someone"})
	img("mongo-7", 10, []string{"mongo:7.0"}, nil)
	img("mongo-6", 5, []string{"mongo:6.0"}, nil)
	img("caddy", 10, []string{"caddy:2"}, nil)
	img("cloudflared-old", 5, []string{"cloudflare/cloudflared:2025.1.0"}, nil)
	img("ghost-cur", 10, []string{fhbuild.Tag("ghost", commitCur)}, map[string]string{LabelModule: "ghost"})
	img("ghost-old", 5, []string{fhbuild.Tag("ghost", commitOld)}, map[string]string{LabelModule: "ghost"})
	img("ghost-loose", 5, nil, map[string]string{LabelModule: "ghost"})
	img("hub-by-hand", 1, []string{"family-hub/hub:mine"}, nil)
	return []string{"sha256:caddy", "sha256:cloudflared-old", "sha256:ghost-cur", "sha256:ghost-loose",
		"sha256:ghost-old", "sha256:hub-by-hand", "sha256:loose-1", "sha256:loose-2", "sha256:mongo-6",
		"sha256:mongo-7", "sha256:other-web-0", "sha256:other-web-1", "sha256:other-web-2", "sha256:other-web-x"}
}

// Nothing that is not the hub's goes: the clean and the measure see only the hub's labels.
func TestCleanNeverTouchesWhatIsNotTheHubs(t *testing.T) {
	e := newResEnv(t)
	removed := e.diskHub(t)
	hubOnly, err := e.disk(t)
	require.NoError(t, err)
	foreign := e.foreignImages()
	e.clk.add(DiskAtMostEvery)
	before, err := e.disk(t)
	require.NoError(t, err)
	assert.Equal(t, hubOnly.Reclaimable, before.Reclaimable, "what is not the hub's is never reclaimable")
	assert.Equal(t, hubOnly.Kinds.Images, before.Kinds.Images, "nor the hub's images")
	assert.Equal(t, hubOnly.Modules, before.Modules, "a module without a record is not one of the hub's")

	_, err = e.s.CleanDisk(t.Context(), "job_dddddddddddddddd", io.Discard)
	require.NoError(t, err)
	left := e.d.diskImageIDs()
	for _, id := range foreign {
		assert.Contains(t, left, id)
	}
	for _, id := range removed {
		assert.NotContains(t, left, id)
	}
	for _, c := range e.d.Calls() {
		if ref, ok := strings.CutPrefix(c, "rmi "); ok {
			assert.False(t, slices.Contains(foreign, ref) || strings.Contains(ref, "ghost") ||
				strings.HasPrefix(ref, "other/") || strings.HasPrefix(ref, "mongo") || strings.HasPrefix(ref, "caddy"),
				"never asked to remove %s", ref)
		}
	}
	after, err := e.disk(t)
	require.NoError(t, err)
	require.NotNil(t, after.Clean.Last)
	assert.Equal(t, before.Reclaimable.Total, after.Clean.Last.Freed, "it frees what it said it would")
}

// After an upgrade by INSTALL.md (`docker compose up -d --build`), the image a service ran before is untagged: the
// newest such image of each service stays for a rollback, the older ones go.
func TestCleanKeepsTheUntaggedRollbackOfAnUpgrade(t *testing.T) {
	e := newResEnv(t)
	compose := map[string]string{labelCompose: "family-hub", labelService: "hub"}
	e.d.addContainer("fh-hub", compose)
	e.d.runFrom("fh-hub", "family-hub/hub:local", "sha256:hub-now")
	img := func(id string, created int64, tags []string) {
		e.d.addDiskImage(image.Summary{ID: "sha256:" + id, Created: created, Size: 50 * mib, RepoTags: tags,
			Labels: compose, Containers: -1})
	}
	img("hub-now", 300, []string{"family-hub/hub:local"})
	img("hub-before", 200, nil)
	img("hub-before-that", 100, []string{"<none>:<none>"})
	d, err := e.disk(t)
	require.NoError(t, err)
	assert.Equal(t, []deployapi.DiskItem{{Item: deployapi.ItemImagesStackOld, Bytes: 50 * uint64(mib)}},
		d.Reclaimable.Items)
	_, err = e.s.CleanDisk(t.Context(), "job_eeeeeeeeeeeeeeee", io.Discard)
	require.NoError(t, err)
	assert.Equal(t, []string{"sha256:hub-before", "sha256:hub-now"}, e.d.diskImageIDs())
}

func buildCacheIDs(d *fakeDocker) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, c := range d.res().buildCache {
		out = append(out, c.ID)
	}
	return out
}

// An image Docker refuses to remove (a container was made from it after the plan was read) stays, without an error,
// and is not counted.
func TestCleanSkipsAnImageInUseMeanwhile(t *testing.T) {
	e := newResEnv(t)
	e.diskHub(t)
	e.d.addContainer("late", nil)
	e.d.runFrom("late", "sha256:lib-old", "sha256:lib-old")
	e.d.exit("late", 0)
	gone, err := e.s.removeImage(t.Context(), image.Summary{ID: "sha256:lib-old", RepoTags: []string{fhbuild.Tag("librus", commitOld)}})
	require.NoError(t, err)
	assert.False(t, gone)
	assert.Contains(t, e.d.diskImageIDs(), "sha256:lib-old")
}

func TestCleanReportsItsJobWhileItRuns(t *testing.T) {
	e := newResEnv(t)
	e.diskHub(t)
	seen := make(chan deployapi.DiskClean, 1)
	w := writerFunc(func(p []byte) (int, error) {
		select {
		case seen <- e.s.cleanState():
		default:
		}
		return len(p), nil
	})
	_, err := e.s.CleanDisk(t.Context(), "job_bbbbbbbbbbbbbbbb", w)
	require.NoError(t, err)
	assert.Equal(t, "job_bbbbbbbbbbbbbbbb", (<-seen).Job)
	assert.Empty(t, e.s.cleanState().Job)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func (e *resEnv) dfs() int {
	n := 0
	for _, c := range e.d.Calls() {
		if c == "df" {
			n++
		}
	}
	return n
}

// A request never measures the disk on its own context nor waits for a measure: it answers the last one at once and
// at most starts one in the background, once per DiskMin, failed ones too.
func TestDiskMeasuresInTheBackground(t *testing.T) {
	e := newResEnv(t)
	release := make(chan struct{})
	e.d.res().diskBlock = release
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := e.s.Disk(gone)
	require.ErrorIs(t, err, ErrDiskNotMeasured, "nothing measured yet: the API answers 503")
	require.Eventually(t, func() bool { return e.dfs() == 1 }, 5*time.Second, time.Millisecond, "a measure started")
	for range 5 {
		_, err = e.s.Disk(t.Context())
		require.ErrorIs(t, err, ErrDiskNotMeasured)
	}
	assert.Equal(t, 1, e.dfs(), "repeated requests start no new measure while one runs")
	close(release)
	e.s.bg.Wait()
	d, err := e.s.Disk(t.Context())
	require.NoError(t, err, "the cancelled request's measure was stored all the same")
	first := d.MeasuredAt
	assert.Equal(t, e.clk.now(), first)
	assert.Equal(t, 1, e.dfs())

	e.clk.add(DiskAtMostEvery - time.Second)
	_, err = e.s.Disk(t.Context())
	require.NoError(t, err)
	e.s.bg.Wait()
	assert.Equal(t, 1, e.dfs(), "at most once a minute")

	e.clk.add(2 * time.Second)
	d, err = e.s.Disk(t.Context())
	require.NoError(t, err)
	assert.Equal(t, first, d.MeasuredAt, "the request answers the last measure at once")
	e.s.bg.Wait()
	assert.Equal(t, 2, e.dfs())
	d, err = e.s.Disk(t.Context())
	require.NoError(t, err)
	assert.Equal(t, e.clk.now(), d.MeasuredAt, "the next one sees the new measure")

	// A failed measure is not tried again before DiskMin either; the last good measure stays.
	e.d.mu.Lock()
	e.d.res().diskErr = errors.New("docker is busy")
	e.d.mu.Unlock()
	e.clk.add(DiskAtMostEvery)
	_, err = e.s.Disk(t.Context())
	require.NoError(t, err)
	e.s.bg.Wait()
	assert.Equal(t, 3, e.dfs())
	for range 3 {
		d, err = e.s.Disk(t.Context())
		require.NoError(t, err)
	}
	e.s.bg.Wait()
	assert.Equal(t, 3, e.dfs(), "the error is kept for a minute")
	assert.Equal(t, e.clk.now().Add(-DiskAtMostEvery), d.MeasuredAt)
	e.clk.add(DiskAtMostEvery)
	_, _ = e.s.Disk(t.Context())
	e.s.bg.Wait()
	assert.Equal(t, 4, e.dfs())
}

func TestDuStack(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "data", "modules", "m1", "db", "a"), 40<<10)
	writeFile(t, filepath.Join(root, "data", "modules", "m1", "data", "b"), 20<<10)
	writeFile(t, filepath.Join(root, "data", "deployer", "state.json"), 4<<10)
	writeFile(t, filepath.Join(root, "src", "x"), 12<<10)
	require.NoError(t, os.Link(filepath.Join(root, "src", "x"), filepath.Join(root, "src", "y")))
	require.NoError(t, os.Symlink("/", filepath.Join(root, "src", "root")))
	u := duStack(root)
	assert.GreaterOrEqual(t, u.ModuleDB["m1"], uint64(40<<10))
	assert.Less(t, u.ModuleDB["m1"], uint64(60<<10))
	assert.GreaterOrEqual(t, u.ModuleFiles["m1"], uint64(20<<10))
	assert.GreaterOrEqual(t, u.HubData, uint64(4<<10))
	assert.GreaterOrEqual(t, u.Files, uint64(12<<10))
	assert.Less(t, u.Files, uint64(24<<10), "a hard link counts once, and a symbolic link is not followed")
}

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte{1}, size), 0o600))
}

func TestRefs(t *testing.T) {
	assert.Equal(t, "mongo", repoOf("mongo:8.0@sha256:abc"))
	assert.Equal(t, "mongo", repoOf("docker.io/library/mongo:8.0"))
	assert.Equal(t, "localhost:5000/x", repoOf("localhost:5000/x:tag"))
	assert.Equal(t, "family-hub/hub", repoOf("family-hub/hub"))
	img := image.Summary{ID: "sha256:1", RepoTags: []string{"moby/buildkit:v0.35.1"},
		RepoDigests: []string{"docker.io/moby/buildkit@sha256:baf"}}
	assert.True(t, matchesRef(img, "moby/buildkit:v0.35.1@sha256:baf"), "by its digest")
	assert.False(t, matchesRef(img, "moby/buildkit:v0.35.1@sha256:other"), "a pinned ref needs the digest")
	assert.True(t, matchesRef(img, "moby/buildkit:v0.35.1"))
	assert.False(t, matchesRef(img, "moby/buildkit"), "latest is another tag")
	assert.True(t, matchesRef(img, "sha256:1"))
	assert.False(t, matchesRef(img, ""))
}

// Until the runner tells which versions are current and previous, no module image is removed.
func TestCleanKeepsModuleImagesWithoutTheRunner(t *testing.T) {
	e := newResEnv(t)
	e.diskHub(t)
	e.s.SetModules(func() map[string][]string { return nil })
	d, err := e.disk(t)
	require.NoError(t, err)
	assert.Zero(t, item(d.Reclaimable.Items, deployapi.ItemImagesModulesOld))
	_, err = e.s.CleanDisk(t.Context(), "job_cccccccccccccccc", io.Discard)
	require.NoError(t, err)
	assert.Contains(t, e.d.diskImageIDs(), "sha256:lib-old")
	assert.Contains(t, e.d.diskImageIDs(), "sha256:kin-stage")
}
