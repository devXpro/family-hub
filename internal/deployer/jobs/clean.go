package jobs

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/build"
)

// JobClean is the kind of the clean job (POST /v1/disk/clean), which no module holds: its Module is "".
// StepClean is its one step.
const (
	JobClean  = "clean"
	StepClean = "clean"
)

// ErrBusy refuses a clean job while a deploy or another clean runs, and a deploy while a clean runs: a deploy's new
// image is no module's current or previous one yet, so a clean beside it could take it.
var ErrBusy = fmt.Errorf("%w: busy", core.ErrConflict)

// DiskCleaner does the clean job's work: it removes what the hub no longer needs, writes what it did to log, and
// returns the step's detail; *runtime.Sampler is one.
type DiskCleaner interface {
	CleanDisk(ctx context.Context, job string, log io.Writer) (string, error)
}

// Clean starts the clean job, unless a deploy or a clean job runs (ErrBusy). Without a DiskCleaner it is
// core.ErrNotFound.
func (r *Runner) Clean() (deployapi.Job, error) {
	if r.d.Cleaner == nil {
		return deployapi.Job{}, fmt.Errorf("the disk clean: %w", core.ErrNotFound)
	}
	return r.launch(JobClean, "", []string{StepClean}, func(ctx context.Context, x *jobRun) error {
		return x.step(StepClean, func() (string, error) {
			return r.d.Cleaner.CleanDisk(ctx, x.j.data.ID, x.j.log)
		})
	})
}

// busyFor refuses kind while a job runs that it must not run beside (ErrBusy); r.mu is held.
func (r *Runner) busyFor(kind string) error {
	if kind != JobClean && kind != deployapi.JobDeploy {
		return nil
	}
	for _, j := range r.live {
		other := j.data.Kind // set at launch and never changed: no lock needed
		if other == JobClean || (kind == JobClean && other == deployapi.JobDeploy) {
			return fmt.Errorf("%w: a %s job runs", ErrBusy, other)
		}
	}
	return nil
}

// KeptImages is the tags of every module's current and previous image, by module id: what the clean job keeps.
func (r *Runner) KeptImages() map[string][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string][]string, len(r.st.Modules))
	for id, rec := range r.st.Modules {
		tags := []string{build.Tag(id, rec.Current.Commit)}
		if rec.Previous != nil {
			tags = append(tags, build.Tag(id, rec.Previous.Commit))
		}
		out[id] = tags
	}
	return out
}

// IsBusy reports whether err is ErrBusy.
func IsBusy(err error) bool { return errors.Is(err, ErrBusy) }
