package runtime

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

// self is the deployer's own container as the runtime found it.
type self struct {
	ID        string       // the full container id
	Image     string       // its image id: the firewall helper runs from it
	ImageRef  string       // the image name it was created from, for when that id is gone (firewall.go, ownImage)
	HostStack string       // the host path of the stack folder: the source of every bind mount
	DNS       []netip.Addr // the resolvers the containers' DNS goes to
}

// reContainerDir finds the container's own directory in /proc/self/mountinfo: Docker bind-mounts /etc/hostname,
// /etc/hosts and /etc/resolv.conf from it.
var reContainerDir = regexp.MustCompile(`/containers/([0-9a-f]{64})/(?:hostname|hosts|resolv\.conf) `)

var reShortID = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// ownContainerID tells which container this process runs in: the id in /proc/self/mountinfo, or else the host
// name, which Docker sets to the id's first 12 characters unless it is told otherwise. "" means it cannot tell.
func ownContainerID(mountinfo []byte, hostname string) string {
	if m := reContainerDir.FindSubmatch(mountinfo); m != nil {
		return string(m[1])
	}
	if reShortID.MatchString(hostname) {
		return hostname
	}
	return ""
}

// locate finds the deployer's own container, the host path of its stack mount and the resolvers its DNS uses. It
// checks that the container sees this process's stack folder: runtime.json must exist in both.
func (h *Host) locate(ctx context.Context) (self, error) {
	id := h.cfg.Self
	if id == "" {
		mi, _ := os.ReadFile("/proc/self/mountinfo")
		hn, _ := os.Hostname()
		id = ownContainerID(mi, hn)
	}
	if id == "" {
		return self{}, errors.New("cannot tell the deployer's own container: it must run in one (FD_SELF names it)")
	}
	res, err := h.docker.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return self{}, fmt.Errorf("inspect the deployer's own container %s: %w", id, err)
	}
	c := res.Container
	s := self{ID: c.ID, Image: c.Image}
	if c.Config != nil {
		s.ImageRef = c.Config.Image
	}
	for _, m := range c.Mounts {
		if m.Type == mount.TypeBind && path.Clean(m.Destination) == h.cfg.StackMount {
			s.HostStack = m.Source
		}
	}
	if s.HostStack == "" {
		return self{}, fmt.Errorf("the deployer's container has no bind mount at %s", h.cfg.StackMount)
	}
	marker := path.Join(h.cfg.StackMount, "data", "deployer", StoreFile)
	if _, err := h.docker.ContainerStatPath(ctx, s.ID, client.ContainerStatPathOptions{Path: marker}); err != nil {
		return self{}, fmt.Errorf("the deployer's container does not see this stack folder's %s at %s: %w",
			StoreFile, marker, err)
	}
	s.DNS = slices.Clone(h.cfg.DNS)
	if len(s.DNS) == 0 {
		conf, err := h.readFile(ctx, s.ID, "/etc/resolv.conf")
		if err != nil {
			return self{}, fmt.Errorf("read the deployer's resolv.conf: %w", err)
		}
		s.DNS = parseResolvConf(conf)
	}
	return s, nil
}

// readFile copies one small file out of a container.
func (h *Host) readFile(ctx context.Context, container, file string) ([]byte, error) {
	res, err := h.docker.CopyFromContainer(ctx, container, client.CopyFromContainerOptions{SourcePath: file})
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Content.Close() }()
	tr := tar.NewReader(res.Content)
	for {
		hdr, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if hdr.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(tr, 64<<10))
		}
	}
}

// parseResolvConf returns the resolvers a container's DNS goes to. Docker writes them into the resolv.conf of a
// container on a user-defined network as "# ExtServers: [a host(b)]": host(...) ones are reached from the host's
// network namespace by the embedded DNS, but build steps on the default bridge still query them directly, so
// both kinds count. Without that comment the nameserver lines count. Loopback addresses, Docker's own 127.0.0.11
// among them, and IPv6 ones are left out.
func parseResolvConf(conf []byte) []netip.Addr {
	var ext, plain []netip.Addr
	add := func(list *[]netip.Addr, s string) {
		a, err := netip.ParseAddr(s)
		if err != nil || !a.Is4() || a.IsLoopback() || a.IsUnspecified() || slices.Contains(*list, a) {
			return
		}
		*list = append(*list, a)
	}
	sc := bufio.NewScanner(bytes.NewReader(conf))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "# ExtServers:"); ok {
			rest = strings.Trim(strings.TrimSpace(rest), "[]")
			for _, f := range strings.Fields(rest) {
				f = strings.TrimSuffix(strings.TrimPrefix(f, "host("), ")")
				add(&ext, f)
			}
			continue
		}
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "nameserver" {
			add(&plain, f[1])
		}
	}
	if len(ext) > 0 {
		return ext
	}
	return plain
}
