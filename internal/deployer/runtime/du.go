package runtime

import (
	"io/fs"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/devXpro/family-hub/internal/deployapi"
)

// statfs is the file system of path: Free is what anyone may still use (Bavail), Reserved what only root may (Bfree
// − Bavail), Used what is taken (Blocks − Bfree).
func statfs(path string) (deployapi.DiskTotals, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return deployapi.DiskTotals{}, err
	}
	bs := nonNegative(st.Bsize)
	return deployapi.DiskTotals{
		Total:    st.Blocks * bs,
		Used:     (st.Blocks - st.Bfree) * bs,
		Free:     st.Bavail * bs,
		Reserved: (st.Bfree - st.Bavail) * bs,
	}, nil
}

// stackUsage is the stack folder on disk, by owner.
type stackUsage struct {
	ModuleDB    map[string]uint64 // data/modules/<id>/db
	ModuleFiles map[string]uint64 // the rest of data/modules/<id>: its data/
	HubData     uint64            // the rest of data/: the hub's database and keys, the deployer's state
	Files       uint64            // everything else: the sources, compose.yml, run/
}

// duStack walks the stack folder once and sums the blocks each file takes (a hard-linked file once), the way du
// does. It never follows a symbolic link; what it cannot read it leaves out.
func duStack(root string) stackUsage {
	u := stackUsage{ModuleDB: map[string]uint64{}, ModuleFiles: map[string]uint64{}}
	type inode struct{ dev, ino uint64 }
	seen := map[inode]bool{}
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && path != root {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			k := inode{dev: nonNegative(st.Dev), ino: st.Ino}
			if seen[k] {
				return nil
			}
			seen[k] = true
		}
		size := nonNegative(st.Blocks) * 512
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		u.add(filepath.ToSlash(rel), size)
		return nil
	})
	return u
}

// add counts size for the stack path rel.
func (u *stackUsage) add(rel string, size uint64) {
	parts := strings.Split(rel, "/")
	switch {
	case parts[0] != "data":
		u.Files += size
	case len(parts) >= 3 && parts[1] == "modules":
		if len(parts) >= 4 && parts[3] == "db" {
			u.ModuleDB[parts[2]] += size
		} else {
			u.ModuleFiles[parts[2]] += size
		}
	default:
		u.HubData += size
	}
}

// nonNegative is a statfs or stat field as a uint64, whatever its type on this OS; a negative one is 0.
func nonNegative[T int32 | int64 | uint32 | uint64](v T) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}
