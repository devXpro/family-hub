package runtime

// The disk of the hub (GET /v1/resources/disk), and what the clean job removes (clean.go).
//
// Every image on the machine is sorted into one class, in this order:
//   - the deployer's helper images (its own image, the firewall's and the tunnel daemon's) and the images the hub's
//     compose services run: images_stack, kept;
//   - the managed databases' images: images_db, kept;
//   - the module builder's image: images_builder, kept;
//   - an image labelled with the hub's compose project (com.docker.compose.project of FD_HUB_CONTAINER), tagged or
//     not: by its com.docker.compose.service, the newest one no container uses is kept for a rollback (images_stack;
//     after an upgrade by INSTALL.md that is the untagged image the service ran before), the older ones are
//     images_stack_old, removed;
//   - a module's image (family-hub.module of a module in this deployer's state, of its fh-mod-<id> repository or
//     untagged): its current or previous version, or one a container uses, is the module's (ModuleDisk.Image), kept;
//     an untagged one no container uses is images_dangling and any other images_modules_old, removed;
//   - anything else is not the hub's and is never touched: other compose projects, images pulled or built by hand,
//     untagged images without those labels, and the images of a module this deployer has no record of.
//
// Docker's build cache is the whole server's, not the hub's alone: the build_cache item and the clean job's prune
// cover every build on the machine.
//
// An image no container uses is one no container, running or not, was created from: Docker itself refuses to remove
// the others without force, which the clean job never uses. An image counts its own layers (Size − SharedSize); a
// kept group adds its largest shared part once, so a module's two versions with common layers are not undercounted.
// What the clean job frees is counted as own layers only: it never claims more than goes.

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// imageFacts is what classifying the images needs.
type imageFacts struct {
	images     []image.Summary
	inUse      map[string]bool     // image ids any container was created from
	project    string              // the hub's compose project; "" without one
	serviceIDs map[string]bool     // image ids the hub's compose services run
	dbIDs      map[string]bool     // image ids the managed databases run
	dbRefs     []string            // the managed databases' pinned images
	builderIDs map[string]bool     // the image id the module builder runs
	builderRef string              // its pinned image
	helperIDs  map[string]bool     // the deployer's own image id
	helperRefs []string            // the firewall's and the tunnel daemon's images
	keep       map[string][]string // module id -> the tags of its current and previous version; nil: keep every one
}

// imagePlan is every image of the hub by class.
type imagePlan struct {
	items   map[string][]image.Summary // by Item*: the core's images
	modules map[string][]image.Summary // by module id: its kept images
}

// removable are the classes the clean job removes.
var removable = []string{deployapi.ItemImagesDangling, deployapi.ItemImagesStackOld, deployapi.ItemImagesModulesOld}

func classifyImages(f imageFacts) imagePlan {
	p := imagePlan{items: map[string][]image.Summary{}, modules: map[string][]image.Summary{}}
	add := func(item string, img image.Summary) { p.items[item] = append(p.items[item], img) }
	byService := map[string][]image.Summary{}
	for _, img := range f.images {
		module := img.Labels[LabelModule]
		switch {
		case f.helperIDs[img.ID] || matchesAny(img, f.helperRefs) || f.serviceIDs[img.ID]:
			add(deployapi.ItemImagesStack, img)
		case f.dbIDs[img.ID] || matchesAny(img, f.dbRefs):
			add(deployapi.ItemImagesDB, img)
		case f.builderIDs[img.ID] || matchesRef(img, f.builderRef):
			add(deployapi.ItemImagesBuilder, img)
		case f.project != "" && img.Labels[labelCompose] == f.project && img.Labels[labelService] != "":
			svc := img.Labels[labelService]
			byService[svc] = append(byService[svc], img)
		case module != "" && (hasRepo(img, NetworkName(module)) || untagged(img)):
			keep, known := f.keep[module]
			switch {
			case f.keep != nil && !known: // no record of it in this deployer: not this hub's
			case f.keep == nil || f.inUse[img.ID] || slices.ContainsFunc(img.RepoTags, func(t string) bool {
				return slices.Contains(keep, t)
			}):
				p.modules[module] = append(p.modules[module], img)
			case untagged(img):
				add(deployapi.ItemImagesDangling, img)
			default:
				add(deployapi.ItemImagesModulesOld, img)
			}
		}
	}
	for _, imgs := range byService {
		// The newest first: the first one no container uses stays for a rollback.
		slices.SortFunc(imgs, func(a, b image.Summary) int {
			return cmp.Or(cmp.Compare(b.Created, a.Created),
				strings.Compare(a.ID, b.ID))
		})
		spare := false
		for _, img := range imgs {
			switch {
			case f.inUse[img.ID]:
				add(deployapi.ItemImagesStack, img)
			case !spare:
				spare = true
				add(deployapi.ItemImagesStack, img)
			default:
				add(deployapi.ItemImagesStackOld, img)
			}
		}
	}
	return p
}

// ownBytes is what an image alone takes: its layers no other image shares.
func ownBytes(img image.Summary) uint64 {
	own := img.Size - max(img.SharedSize, 0)
	if own < 0 {
		return 0
	}
	return uint64(own)
}

// ownSum is what removing imgs frees at least.
func ownSum(imgs []image.Summary) uint64 {
	var n uint64
	for _, img := range imgs {
		n += ownBytes(img)
	}
	return n
}

// groupBytes is what a kept group of images takes: their own layers, and their largest shared part once.
func groupBytes(imgs []image.Summary) uint64 {
	var shared int64
	for _, img := range imgs {
		shared = max(shared, img.SharedSize)
	}
	return ownSum(imgs) + uint64(max(shared, 0))
}

// itemBytes is an item's bytes: own layers for what the clean job removes, the group's for what stays.
func (p imagePlan) itemBytes(item string) uint64 {
	if slices.Contains(removable, item) {
		return ownSum(p.items[item])
	}
	return groupBytes(p.items[item])
}

func untagged(img image.Summary) bool {
	for _, t := range img.RepoTags {
		if t != "<none>:<none>" {
			return false
		}
	}
	return true
}

// hasRepo reports whether one of the image's tags is of repository repo.
func hasRepo(img image.Summary, repo string) bool {
	for _, t := range img.RepoTags {
		if repoOf(t) == repo {
			return true
		}
	}
	return false
}

// repoOf is the repository of an image reference, normalized: mongo:8.0@sha256:… and docker.io/library/mongo are
// both mongo.
func repoOf(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		ref = ref[:i]
	}
	ref = strings.TrimPrefix(ref, "docker.io/")
	return strings.TrimPrefix(ref, "library/")
}

// matchesRef reports whether the image is ref: by its digest when ref pins one, else by its tag.
func matchesRef(img image.Summary, ref string) bool {
	if ref == "" {
		return false
	}
	if strings.HasPrefix(ref, "sha256:") {
		return img.ID == ref
	}
	name, digest, pinned := strings.Cut(ref, "@")
	if pinned {
		for _, d := range img.RepoDigests {
			r, dd, _ := strings.Cut(d, "@")
			if dd == digest && repoOf(r) == repoOf(name) {
				return true
			}
		}
		return false
	}
	if !strings.Contains(name[strings.LastIndex(name, "/")+1:], ":") {
		name += ":latest"
	}
	for _, t := range img.RepoTags {
		if t == name || (repoOf(t) == repoOf(name) && tagOf(t) == tagOf(name)) {
			return true
		}
	}
	return false
}

func tagOf(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[i+1:]
	}
	return "latest"
}

func matchesAny(img image.Summary, refs []string) bool {
	return slices.ContainsFunc(refs, func(r string) bool { return matchesRef(img, r) })
}

// diskFacts is one read of everything the disk answer and the clean job need.
type diskFacts struct {
	totals     deployapi.DiskTotals
	usage      client.DiskUsageResult
	plan       imagePlan
	buildCache uint64 // Docker's build cache
	buildFree  uint64 // its unused part: what the clean job's prune removes
	builder    uint64 // the module builder's state volume
}

// readImages classifies the images on the machine as the clean job would.
func (s *Sampler) readImages(ctx context.Context, usage client.DiskUsageResult) (imagePlan, error) {
	all, err := s.h.docker.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return imagePlan{}, fmt.Errorf("list containers: %w", err)
	}
	project, err := s.hubProject(ctx)
	if err != nil {
		return imagePlan{}, err
	}
	stack, err := s.h.known()
	if err != nil {
		return imagePlan{}, err
	}
	f := imageFacts{
		images: usage.Images.Items, inUse: map[string]bool{}, project: project, serviceIDs: map[string]bool{},
		dbIDs: map[string]bool{}, builderIDs: map[string]bool{}, helperIDs: map[string]bool{},
		builderRef: s.cfg.BuilderImage, keep: s.versions(),
		helperRefs: []string{s.h.cfg.FirewallImage, s.h.cfg.Tunnels.Image},
	}
	for _, k := range dbKinds {
		f.dbRefs = append(f.dbRefs, k.image)
	}
	if self := s.h.selfInfo(); self.Image != "" {
		f.helperIDs[self.Image] = true
	}
	for _, c := range all.Items {
		f.inUse[c.ImageID] = true
		name := strings.TrimPrefix(firstName(c.Names), "/")
		switch {
		case project != "" && c.Labels[labelCompose] == project, project == "" && name == s.h.cfg.Hub && name != "":
			f.serviceIDs[c.ImageID] = true
		case stack != "" && c.Labels[LabelStack] == stack && c.Labels[LabelRole] == RoleDB:
			f.dbIDs[c.ImageID] = true
		case name == s.cfg.Builder && c.Labels[LabelRole] == roleBuilder:
			f.builderIDs[c.ImageID] = true
		}
	}
	return classifyImages(f), nil
}

// readDisk reads the file system, Docker's disk usage and the images.
func (s *Sampler) readDisk(ctx context.Context) (diskFacts, error) {
	totals, err := s.cfg.Statfs(s.h.cfg.StackDir)
	if err != nil {
		return diskFacts{}, fmt.Errorf("statfs %s: %w", s.h.cfg.StackDir, err)
	}
	usage, err := s.h.docker.DiskUsage(ctx, client.DiskUsageOptions{Images: true, BuildCache: true, Volumes: true,
		Verbose: true})
	if err != nil {
		return diskFacts{}, fmt.Errorf("docker disk usage: %w", err)
	}
	plan, err := s.readImages(ctx, usage)
	if err != nil {
		return diskFacts{}, err
	}
	f := diskFacts{totals: totals, usage: usage, plan: plan}
	f.buildCache, f.buildFree = buildCacheBytes(usage.BuildCache)
	for _, v := range usage.Volumes.Items {
		if v.Name == s.cfg.Builder+"-state" && v.UsageData != nil && v.UsageData.Size > 0 {
			f.builder = uint64(v.UsageData.Size)
		}
	}
	return f, nil
}

// buildCacheBytes is Docker's build cache and its unused part, which `docker builder prune --all` removes. It is
// the whole server's build cache, every build's on the machine, not the hub's alone. Shared records are counted in
// the records that share them.
func buildCacheBytes(b client.BuildCacheDiskUsage) (total, unused uint64) {
	if len(b.Items) == 0 {
		return uint64(max(b.TotalSize, 0)), uint64(max(b.Reclaimable, 0))
	}
	for _, r := range b.Items {
		if r.Shared || r.Size <= 0 {
			continue
		}
		total += uint64(r.Size)
		if !r.InUse {
			unused += uint64(r.Size)
		}
	}
	return total, unused
}

// hubProject is the compose project of FD_HUB_CONTAINER; "" without one.
func (s *Sampler) hubProject(ctx context.Context) (string, error) {
	s.projectMu.Lock()
	defer s.projectMu.Unlock()
	if s.project != "" || s.h.cfg.Hub == "" {
		return s.project, nil
	}
	res, err := s.h.docker.ContainerInspect(ctx, s.h.cfg.Hub, client.ContainerInspectOptions{})
	switch {
	case cerrdefs.IsNotFound(err):
		return "", nil // being made again: found next time
	case err != nil:
		return "", fmt.Errorf("inspect the hub's container: %w", err)
	}
	if res.Container.Config != nil {
		s.project = res.Container.Config.Labels[labelCompose]
	}
	return s.project, nil
}

// measureDisk measures the disk now.
func (s *Sampler) measureDisk(ctx context.Context) error {
	f, err := s.readDisk(ctx)
	if err != nil {
		return err
	}
	du := duStack(s.h.cfg.StackDir)
	d := diskAnswer(f, du)
	d.MeasuredAt = s.cfg.Now().UTC()
	s.mu.Lock()
	s.disk = &d
	s.mu.Unlock()
	return nil
}

// diskAnswer puts the facts together.
func diskAnswer(f diskFacts, du stackUsage) deployapi.Disk {
	d := deployapi.Disk{Disk: f.totals, Modules: []deployapi.ModuleDisk{}, Core: []deployapi.DiskItem{},
		Reclaimable: deployapi.Reclaimable{Items: []deployapi.DiskItem{}}}
	addCore := func(item string, n uint64) {
		if n > 0 {
			d.Core = append(d.Core, deployapi.DiskItem{Item: item, Bytes: n})
		}
	}
	addCore(deployapi.ItemBuildCache, f.buildCache)
	addCore(deployapi.ItemBuilderCache, f.builder)
	var images uint64
	for _, item := range []string{deployapi.ItemImagesStack, deployapi.ItemImagesStackOld, deployapi.ItemImagesDB,
		deployapi.ItemImagesBuilder, deployapi.ItemImagesDangling, deployapi.ItemImagesModulesOld} {
		n := f.plan.itemBytes(item)
		images += n
		addCore(item, n)
	}
	addCore(deployapi.ItemDataHub, du.HubData)
	addCore(deployapi.ItemFiles, du.Files)

	ids := map[string]bool{}
	for id := range f.plan.modules {
		ids[id] = true
	}
	for id := range du.ModuleDB {
		ids[id] = true
	}
	for id := range du.ModuleFiles {
		ids[id] = true
	}
	data := du.HubData
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		imgs := f.plan.modules[id]
		m := deployapi.ModuleDisk{Module: id, Image: groupBytes(imgs), ImageVersions: len(imgs),
			DB: du.ModuleDB[id], Files: du.ModuleFiles[id]}
		images += m.Image
		data += m.DB + m.Files
		d.Modules = append(d.Modules, m)
	}
	d.Kinds = deployapi.DiskKinds{BuildCache: f.buildCache + f.builder, Images: images, Data: data, Files: du.Files}
	d.Reclaimable = reclaimable(f)
	return d
}

// reclaimable is what the clean job would remove now, item by item.
func reclaimable(f diskFacts) deployapi.Reclaimable {
	r := deployapi.Reclaimable{Items: []deployapi.DiskItem{}}
	add := func(item string, n uint64) {
		if n > 0 {
			r.Items = append(r.Items, deployapi.DiskItem{Item: item, Bytes: n})
			r.Total += n
		}
	}
	add(deployapi.ItemBuildCache, f.buildFree)
	for _, item := range removable {
		add(item, f.plan.itemBytes(item))
	}
	return r
}

// ErrDiskNotMeasured is Disk's error before a disk measure ever succeeded; the API answers it 503.
var ErrDiskNotMeasured error = notMeasured{}

type notMeasured struct{}

func (notMeasured) Error() string     { return "the disk is not measured yet" }
func (notMeasured) Unavailable() bool { return true }

// diskTimeout bounds one disk measure: Docker's system df and the walk of the stack folder.
const diskTimeout = 5 * time.Minute

func (s *Sampler) diskLoop(ctx context.Context) {
	for {
		s.mu.Lock()
		done := s.startDisk()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-done:
		}
		t := time.NewTimer(s.cfg.DiskEvery)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// startDisk starts a disk measure in the background, on the Sampler's own context and never a request's, unless one
// runs already; it returns a channel that closes when the measure in flight ends. s.mu must be held.
func (s *Sampler) startDisk() <-chan struct{} {
	if s.diskRun != nil {
		return s.diskRun
	}
	done := make(chan struct{})
	s.diskRun, s.diskTried = done, s.cfg.Now()
	life := s.life
	s.bg.Go(func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(life, diskTimeout)
		defer cancel()
		s.diskMu.Lock()
		err := s.measureDisk(ctx)
		s.diskMu.Unlock()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.diskRun = nil
		switch {
		case err == nil:
			s.diskFailing = false
		case !s.diskFailing && life.Err() == nil:
			s.diskFailing = true
			s.log.Warn("measure the disk; retrying", zap.Error(err))
		}
	})
	return done
}

// Disk is GET /v1/resources/disk: the last measure at once, with the clean job's state. When the last measure
// started DiskMin ago or longer (a failed one too), it starts one in the background, which the next call sees; the
// request never waits for it nor lends it its context. Before a measure ever succeeded it is ErrDiskNotMeasured.
func (s *Sampler) Disk(context.Context) (deployapi.Disk, error) {
	s.mu.Lock()
	if s.diskRun == nil && (s.diskTried.IsZero() || s.cfg.Now().Sub(s.diskTried) >= s.cfg.DiskMin) {
		s.startDisk()
	}
	if s.disk == nil {
		s.mu.Unlock()
		return deployapi.Disk{}, ErrDiskNotMeasured
	}
	d := *s.disk
	s.mu.Unlock()
	d.Clean = s.cleanState()
	return d, nil
}

// cleanState is the clean job that runs and the last one that ended.
func (s *Sampler) cleanState() deployapi.DiskClean {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := deployapi.DiskClean{Job: s.cleanJob}
	if s.lastClean != nil {
		last := *s.lastClean
		last.Items = slices.Clone(last.Items)
		c.Last = &last
	}
	return c
}
