package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/build"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

// The fake Docker's resources: stats by container name, the machine's cores, the image list of `docker system df`
// (apart from the images ImageInspect knows), the build cache and the volumes.
type fakeResources struct {
	stats      map[string]container.StatsResponse // by container name
	ncpu       int
	diskImages []image.Summary
	buildCache []build.CacheRecord
	volumes    []volume.Volume
	diskBlock  chan struct{} // when set, DiskUsage waits for it to close, or fails when its context ends first
	diskErr    error         // when set, DiskUsage fails with it
}

func (f *fakeDocker) res() *fakeResources {
	if f.resources == nil {
		f.resources = &fakeResources{stats: map[string]container.StatsResponse{}}
	}
	return f.resources
}

// setStats sets what ContainerStats answers for a container.
func (f *fakeDocker) setStats(name string, st container.StatsResponse) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.res().stats[name] = st
}

// addDiskImage adds an image to the list of `docker system df`.
func (f *fakeDocker) addDiskImage(img image.Summary) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.res().diskImages = append(f.res().diskImages, img)
}

// diskImageIDs is the ids of the images still in the list.
func (f *fakeDocker) diskImageIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, img := range f.res().diskImages {
		out = append(out, img.ID)
	}
	slices.Sort(out)
	return out
}

// runFrom makes a container's image id imageID, as when it was created from that image.
func (f *fakeDocker) runFrom(name, imageRef, imageID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(name)
	c.cfg.Image, c.imageID = imageRef, imageID
}

func (f *fakeDocker) ContainerStats(_ context.Context, ref string, _ client.ContainerStatsOptions) (client.ContainerStatsResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containerLocked(ref)
	if c == nil {
		return client.ContainerStatsResult{}, notFound("container " + ref)
	}
	st, ok := f.res().stats[c.name]
	if !ok {
		st = container.StatsResponse{Read: time.Now()}
	}
	if !c.running {
		st = container.StatsResponse{} // Docker answers zeros for a stopped container
	}
	data, _ := json.Marshal(st)
	return client.ContainerStatsResult{Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func (f *fakeDocker) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return client.SystemInfoResult{Info: system.Info{NCPU: f.res().ncpu}}, nil
}

func (f *fakeDocker) DiskUsage(ctx context.Context, o client.DiskUsageOptions) (client.DiskUsageResult, error) {
	f.mu.Lock()
	f.call("df")
	block := f.res().diskBlock
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return client.DiskUsageResult{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.res()
	if r.diskErr != nil {
		return client.DiskUsageResult{}, r.diskErr
	}
	var out client.DiskUsageResult
	if o.Images {
		out.Images.Items = slices.Clone(r.diskImages)
	}
	if o.BuildCache {
		out.BuildCache.Items = slices.Clone(r.buildCache)
	}
	if o.Volumes {
		out.Volumes.Items = slices.Clone(r.volumes)
	}
	return out, nil
}

func (f *fakeDocker) ImageList(context.Context, client.ImageListOptions) (client.ImageListResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return client.ImageListResult{Items: slices.Clone(f.res().diskImages)}, nil
}

// ImageRemove removes a tag, and the image with its last one; by id, an untagged image. Like Docker without force,
// it refuses an image a container (running or not) was created from.
func (f *fakeDocker) ImageRemove(_ context.Context, ref string, _ client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("rmi %s", ref)
	r := f.res()
	i := slices.IndexFunc(r.diskImages, func(img image.Summary) bool {
		return img.ID == ref || slices.Contains(img.RepoTags, ref)
	})
	if i < 0 {
		return client.ImageRemoveResult{}, notFound("image " + ref)
	}
	img := &r.diskImages[i]
	for _, c := range f.containers {
		if c.imageID == img.ID || c.cfg.Image == img.ID {
			return client.ImageRemoveResult{}, cerrdefs.ErrConflict.WithMessage("image is being used by container " + c.id)
		}
	}
	if ref != img.ID {
		img.RepoTags = slices.DeleteFunc(slices.Clone(img.RepoTags), func(t string) bool { return t == ref })
		if len(img.RepoTags) > 0 {
			return client.ImageRemoveResult{}, nil
		}
	} else if len(img.RepoTags) > 1 {
		return client.ImageRemoveResult{}, cerrdefs.ErrConflict.WithMessage("image is referenced in multiple repositories")
	}
	r.diskImages = slices.Delete(r.diskImages, i, i+1)
	return client.ImageRemoveResult{}, nil
}

func (f *fakeDocker) BuildCachePrune(_ context.Context, o client.BuildCachePruneOptions) (client.BuildCachePruneResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.call("builder prune all=%v", o.All)
	r := f.res()
	var out build.CachePruneReport
	r.buildCache = slices.DeleteFunc(r.buildCache, func(c build.CacheRecord) bool {
		if c.InUse || (!o.All && c.Shared) {
			return false
		}
		out.CachesDeleted = append(out.CachesDeleted, c.ID)
		if !c.Shared {
			out.SpaceReclaimed += uint64(c.Size) //nolint:gosec // G115: test sizes are positive
		}
		return true
	})
	return client.BuildCachePruneResult{Report: out}, nil
}
