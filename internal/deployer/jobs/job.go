package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/internal/deployer/check"
)

// job is a running job.
type job struct {
	mu   sync.Mutex
	data deployapi.Job
	log  *logBuffer
}

func (j *job) snapshot() deployapi.Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := j.data
	out.Steps = append([]deployapi.Step(nil), j.data.Steps...)
	out.LogTail = j.log.Tail()
	return out
}

func (j *job) setStep(name, st, detail string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := range j.data.Steps {
		if j.data.Steps[i].Name == name {
			j.data.Steps[i].State, j.data.Steps[i].Detail = st, detail
		}
	}
}

// launch starts a job of kind on module unless the module is busy or the deployer is stopping. While the
// firewall is down only stop and remove start: the others would build or start a module.
func (r *Runner) launch(kind, module string, steps []string, work func(ctx context.Context, x *jobRun) error) (deployapi.Job, error) {
	if kind != deployapi.JobStop && kind != deployapi.JobRemove && kind != JobClean {
		if err := r.firewallDown(); err != nil {
			return deployapi.Job{}, fmt.Errorf("%w: %w", core.ErrConflict, err)
		}
	}
	j := &job{log: newLog(), data: deployapi.Job{
		ID: core.NewID(PrefixJob), Module: module, Kind: kind, State: deployapi.JobRunning, StartedAt: r.now(),
	}}
	for _, s := range steps {
		j.data.Steps = append(j.data.Steps, deployapi.Step{Name: s, State: deployapi.JobQueued})
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return deployapi.Job{}, fmt.Errorf("%w: the deployer is stopping", core.ErrConflict)
	}
	if err := r.busyFor(kind); err != nil {
		r.mu.Unlock()
		return deployapi.Job{}, err
	}
	if holder, busy := r.active[module]; busy {
		r.mu.Unlock()
		return deployapi.Job{}, fmt.Errorf("%w: %s is busy with %s", core.ErrConflict, module, holder)
	}
	r.active[module] = j.data.ID
	r.live[j.data.ID] = j
	r.wg.Add(1)
	r.mu.Unlock()

	r.d.Log.Info("job started", zap.String("job", j.data.ID), zap.String("kind", kind), zap.String("module", module))
	r.persist(j.snapshot())
	go func() {
		defer r.wg.Done()
		err := work(r.ctx, &jobRun{r: r, j: j})
		r.finish(j, err)
	}()
	return j.snapshot(), nil
}

func (r *Runner) finish(j *job, err error) {
	j.mu.Lock()
	stepFailed := false
	for _, s := range j.data.Steps {
		stepFailed = stepFailed || s.State == deployapi.JobFailed
	}
	j.mu.Unlock()
	if err != nil && !stepFailed {
		_, _ = fmt.Fprintf(j.log, "job failed: %s\n", j.log.redactString(r.describe(err)))
	}
	j.log.flush()
	j.mu.Lock()
	j.data.FinishedAt = r.now()
	j.data.State = deployapi.JobSucceeded
	if err != nil {
		j.data.State = deployapi.JobFailed
	}
	j.mu.Unlock()
	snap := j.snapshot()
	r.persist(snap)

	r.mu.Lock()
	delete(r.live, snap.ID)
	if r.active[snap.Module] == snap.ID {
		delete(r.active, snap.Module)
	}
	r.finished = append(r.finished, snap)
	if len(r.finished) > finishedKept {
		r.finished = append([]deployapi.Job(nil), r.finished[len(r.finished)-finishedKept:]...)
	}
	r.mu.Unlock()
	r.d.Log.Info("job finished", zap.String("job", snap.ID), zap.String("kind", snap.Kind),
		zap.String("module", snap.Module), zap.String("state", snap.State))
	if r.onFinish != nil {
		r.onFinish(snap)
	}
}

// describe is an error as a step shows it: short, and plain about a shutdown.
func (r *Runner) describe(err error) string {
	if errors.Is(err, context.Canceled) && r.ctx.Err() != nil {
		return "interrupted: the deployer is stopping"
	}
	msg := err.Error()
	if len(msg) > maxDetail {
		msg = msg[:maxDetail] + "..."
	}
	return msg
}

// persist writes a job's record to data/deployer/jobs.
func (r *Runner) persist(j deployapi.Job) {
	data, err := json.MarshalIndent(j, "", "  ")
	if err == nil {
		err = writeAtomic(filepath.Join(r.cfg.JobsDir, j.ID+".json"), append(data, '\n'))
	}
	if err != nil {
		r.d.Log.Warn("save a job", zap.String("job", j.ID), zap.Error(err))
	}
}

// recoverJobs marks the jobs a crashed or killed run left unfinished as failed, and drops old job records.
func (r *Runner) recoverJobs() {
	entries, err := os.ReadDir(r.cfg.JobsDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !reJob.MatchString(id) {
			continue
		}
		path := filepath.Join(r.cfg.JobsDir, name)
		info, err := e.Info()
		if err != nil {
			continue
		}
		if r.now().Sub(info.ModTime()) > jobRetention {
			_ = os.Remove(path)
			continue
		}
		data, err := os.ReadFile(path) //nolint:gosec // G304: a job file of the deployer's own directory
		if err != nil {
			continue
		}
		var j deployapi.Job
		if json.Unmarshal(data, &j) != nil || j.State == deployapi.JobSucceeded || j.State == deployapi.JobFailed {
			continue
		}
		j.State, j.FinishedAt = deployapi.JobFailed, r.now()
		for i := range j.Steps {
			if j.Steps[i].State == deployapi.JobRunning {
				j.Steps[i].State, j.Steps[i].Detail = deployapi.JobFailed, "interrupted: the deployer restarted"
			}
		}
		r.persist(j)
	}
}

// jobRun is what a job's work function uses.
type jobRun struct {
	r *Runner
	j *job
}

// step runs fn as the named step; its detail and error are redacted before they are shown.
func (x *jobRun) step(name string, fn func() (string, error)) error {
	x.j.setStep(name, deployapi.JobRunning, "")
	x.r.persist(x.j.snapshot())
	detail, err := fn()
	if err != nil {
		return x.fail(name, err)
	}
	x.j.setStep(name, deployapi.JobSucceeded, x.j.log.redactString(detail))
	x.r.persist(x.j.snapshot())
	return nil
}

// fail marks the named step failed with err and returns err.
func (x *jobRun) fail(name string, err error) error {
	msg := x.j.log.redactString(x.r.describe(err))
	x.j.setStep(name, deployapi.JobFailed, msg)
	_, _ = fmt.Fprintf(x.j.log, "%s failed: %s\n", name, msg)
	x.r.persist(x.j.snapshot())
	return err
}

// problems writes problems to the log and fails when one is fatal.
func (x *jobRun) problems(ps []deployapi.Problem) (string, error) {
	fatal, warn := 0, 0
	first := ""
	for _, p := range ps {
		kind := "warning"
		if p.Fatal {
			kind = "fatal"
			fatal++
			if first == "" {
				first = p.Code + ": " + p.Message
			}
		} else {
			warn++
		}
		_, _ = fmt.Fprintf(x.j.log, "%s %s: %s\n", kind, p.Code, p.Message)
	}
	if fatal > 0 {
		return "", fmt.Errorf("%w: %d fatal problem(s), the first: %s", check.ErrInvalid, fatal, first)
	}
	if warn > 0 {
		return fmt.Sprintf("%d warning(s)", warn), nil
	}
	return "no problems", nil
}
