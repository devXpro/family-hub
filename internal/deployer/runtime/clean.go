package runtime

// The clean job's work (POST /v1/disk/clean, docs/SECURITY.md "Freeing disk space"). It removes exactly the
// removable classes of disk.go, read again when it starts, and Docker's unused build cache:
//   - untagged images no container uses that carry the label of a module in this deployer's state;
//   - the images of the hub's compose project (by its label) that no container uses, but the newest of each service
//     (a rollback, tagged or not);
//   - module images that are neither the current nor the previous version and that no container uses, of the modules
//     in this deployer's state;
//   - the build cache no build uses (`docker builder prune --all`): the one thing it does on the whole server, since
//     Docker's build cache is shared by every build on the machine.
//
// It never removes with force, so Docker itself refuses an image a container was created from, and it never touches
// volumes, the stack folder, the databases' or the module builder's images, the deployer's helper images, the module
// builder's state, or any image without the hub's labels: other compose projects, images pulled or built by hand,
// and the images of a module this deployer has no record of.

import (
	"context"
	"errors"
	"fmt"
	"io"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// CleanDisk removes what the hub no longer needs, writes what it did to log, records the result as the last clean
// (Disk's Clean.Last) and measures the disk again. job is the clean job's id, which Disk reports while it runs.
func (s *Sampler) CleanDisk(ctx context.Context, job string, log io.Writer) (string, error) {
	s.cleanMu.Lock()
	defer s.cleanMu.Unlock()
	s.mu.Lock()
	s.cleanJob = job
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cleanJob = ""
		s.mu.Unlock()
	}()

	f, err := s.readDisk(ctx)
	if err != nil {
		return "", err
	}
	res := deployapi.CleanResult{Items: []deployapi.DiskItem{}}
	var errs []error
	for _, item := range removable {
		imgs := f.plan.items[item]
		if len(imgs) == 0 {
			continue
		}
		var freed uint64
		removed := 0
		for _, img := range imgs {
			gone, err := s.removeImage(ctx, img)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if gone {
				freed += ownBytes(img)
				removed++
			}
		}
		_, _ = fmt.Fprintf(log, "%s: removed %d of %d images, %s\n", itemWords[item], removed, len(imgs), fmtBytes(freed))
		if freed > 0 {
			res.Items = append(res.Items, deployapi.DiskItem{Item: item, Bytes: freed})
		}
	}
	pr, err := s.h.docker.BuildCachePrune(ctx, client.BuildCachePruneOptions{All: true})
	if err != nil {
		errs = append(errs, fmt.Errorf("prune the build cache: %w", err))
	} else {
		_, _ = fmt.Fprintf(log, "%s: removed %d records, %s\n", itemWords[deployapi.ItemBuildCache],
			len(pr.Report.CachesDeleted), fmtBytes(pr.Report.SpaceReclaimed))
		if pr.Report.SpaceReclaimed > 0 {
			res.Items = append([]deployapi.DiskItem{{Item: deployapi.ItemBuildCache, Bytes: pr.Report.SpaceReclaimed}},
				res.Items...)
		}
	}
	for _, it := range res.Items {
		res.Freed += it.Bytes
	}
	_, _ = fmt.Fprintf(log, "freed %s\n", fmtBytes(res.Freed))
	s.mu.Lock()
	s.lastClean = &deployapi.CleanDone{At: s.cfg.Now().UTC(), CleanResult: res}
	s.mu.Unlock()
	s.log.Info("cleaned the disk", zap.Uint64("freed", res.Freed), zap.Int("errors", len(errs)))

	s.diskMu.Lock()
	if err := s.measureDisk(ctx); err != nil {
		s.log.Warn("measure the disk after the clean", zap.Error(err))
	}
	s.diskMu.Unlock()
	return "freed " + fmtBytes(res.Freed), errors.Join(errs...)
}

// removeImage removes an image by its tags, or by its id when it has none, never with force. It reports whether
// the image is gone through it; an image a container holds (Docker's conflict) or that is gone already is left out
// without an error.
func (s *Sampler) removeImage(ctx context.Context, img image.Summary) (bool, error) {
	refs := []string{img.ID}
	if !untagged(img) {
		refs = img.RepoTags
	}
	for _, ref := range refs {
		_, err := s.h.docker.ImageRemove(ctx, ref, client.ImageRemoveOptions{PruneChildren: true})
		switch {
		case err == nil:
		case cerrdefs.IsNotFound(err):
			return false, nil
		case cerrdefs.IsConflict(err):
			s.log.Info("an image is in use; kept", zap.String("image", shortID(img.ID)))
			return false, nil
		default:
			return false, fmt.Errorf("remove image %s: %w", shortID(img.ID), err)
		}
	}
	return true, nil
}

// itemWords name the items in the clean job's log.
var itemWords = map[string]string{
	deployapi.ItemBuildCache:       "Docker's build cache of the whole server",
	deployapi.ItemImagesDangling:   "untagged images",
	deployapi.ItemImagesStackOld:   "old images of the hub's services",
	deployapi.ItemImagesModulesOld: "old module images",
}

// fmtBytes is a size for the log: 1024-based, one decimal from KB.
func fmtBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, suffix := float64(n), ""
	for _, s := range []string{"KB", "MB", "GB", "TB"} {
		v /= unit
		suffix = s
		if v < unit {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", v, suffix)
}
