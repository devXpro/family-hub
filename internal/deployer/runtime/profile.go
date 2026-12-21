package runtime

import (
	"fmt"
	"maps"
	"path/filepath"
	"strconv"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// limits are a container's resources: the manifest's within the caps of docs/SECURITY.md §5.
type limits struct {
	memory   int64 // bytes
	nanoCPUs int64
	pids     int64
}

func moduleLimits(l contract.Limits) (limits, error) {
	out := limits{memory: contract.DefaultMemoryBytes, nanoCPUs: int64(contract.DefaultCPUs * 1e9), pids: contract.DefaultPIDs}
	if l.Memory != "" {
		n, err := contract.MemoryBytes(l.Memory)
		if err != nil || n <= 0 || n > contract.MaxMemoryBytes {
			return out, fmt.Errorf("limits.memory %q is outside 1 byte to 2g", l.Memory)
		}
		out.memory = n
	}
	if l.CPUs != 0 {
		if l.CPUs < 0 || l.CPUs > contract.MaxCPUs {
			return out, fmt.Errorf("limits.cpus %g is outside 0 to %g", l.CPUs, contract.MaxCPUs)
		}
		out.nanoCPUs = int64(l.CPUs * 1e9)
	}
	if l.PIDs != 0 {
		if l.PIDs < 0 || l.PIDs > contract.MaxPIDs {
			return out, fmt.Errorf("limits.pids %d is outside 0 to %d", l.PIDs, contract.MaxPIDs)
		}
		out.pids = int64(l.PIDs)
	}
	return out, nil
}

// hardened is the part of the profile every container of a module shares, its database included: no restart
// policy (the deployer supervises), a read-only root, a tmpfs /tmp, no capabilities, no new privileges, Docker's
// default seccomp and AppArmor profiles, private namespaces, no ports, the json-file log with rotation.
func hardened(networkMode string, l limits, tmpfs map[string]string, mounts []mount.Mount) *container.HostConfig {
	pids := l.pids
	fs := map[string]string{mountTmp: tmpfsTmp}
	maps.Copy(fs, tmpfs)
	return &container.HostConfig{
		NetworkMode:    container.NetworkMode(networkMode),
		RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyDisabled},
		ReadonlyRootfs: true,
		Tmpfs:          fs,
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{"no-new-privileges:true"},
		IpcMode:        container.IPCModePrivate,
		LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "10m", "max-file": "3"}},
		Mounts:         mounts,
		Resources: container.Resources{
			Memory: l.memory, MemorySwap: l.memory, NanoCPUs: l.nanoCPUs, PidsLimit: &pids,
		},
	}
}

func bind(source, target string, readOnly bool) mount.Mount {
	return mount.Mount{Type: mount.TypeBind, Source: source, Target: target, ReadOnly: readOnly}
}

// moduleBox is one module container to create: the main container or a process.
type moduleBox struct {
	spec      jobs.Spec
	process   string // "" for the main container
	user      user
	volumes   map[string]struct{} // the image's VOLUMEs
	issuer    string
	stack     string
	sandbox   string   // the sandbox run, "" outside the sandbox
	name      string   // the container's name
	networks  []string // the first one is the container's network mode
	hub       string   // the host path of the directory mounted at /run/hub, which holds identity.jwks
	secrets   string   // the host path of the secrets directory
	data      string   // the host path of /data; "" with tmpfs instead (the sandbox)
	dataTmpfs bool     // a fresh tmpfs /data, for the sandbox
}

// create returns the container's configuration under the runtime profile of docs/SECURITY.md §5. The only mounts
// are the directory of the JWKS, the secrets and /data; nothing is published.
func (b moduleBox) create() (client.ContainerCreateOptions, error) {
	m := b.spec.Manifest
	l, err := moduleLimits(m.Limits)
	if err != nil {
		return client.ContainerCreateOptions{}, err
	}
	env := []string{
		contract.EnvModuleID + "=" + b.spec.ID,
		contract.EnvIssuer + "=" + b.issuer,
		contract.EnvJWKSFile + "=" + mountJWKS,
		contract.EnvSecretsDir + "=" + mountSecrets,
		contract.EnvKEKFile + "=" + filepath.Join(mountSecrets, contract.SecretKEK),
	}
	mounts := []mount.Mount{bind(b.hub, mountHub, true), bind(b.secrets, mountSecrets, true)}
	tmpfs := map[string]string{}
	dataTmpfs := "rw,noexec,nosuid,size=256m,mode=0700,uid=" + strconv.Itoa(b.user.UID) + ",gid=" + strconv.Itoa(b.user.GID)
	switch {
	case m.Storage.Volume && b.dataTmpfs:
		tmpfs[mountData] = dataTmpfs
		env = append(env, contract.EnvDataDir+"="+mountData)
	case m.Storage.Volume:
		mounts = append(mounts, bind(b.data, mountData, false))
		env = append(env, contract.EnvDataDir+"="+mountData)
	default:
		// An image that declares VOLUME /data gets a small tmpfs there, never an anonymous volume.
		if _, ok := b.volumes[mountData]; ok {
			tmpfs[mountData] = "rw,noexec,nosuid,size=16m,mode=0700,uid=" + strconv.Itoa(b.user.UID) + ",gid=" + strconv.Itoa(b.user.GID)
		}
	}
	if m.Storage.Database != "" {
		env = append(env, contract.EnvDBURLFile+"="+filepath.Join(mountSecrets, contract.SecretDBURL))
	}

	labels := map[string]string{
		LabelStack: b.stack, LabelModule: b.spec.ID, LabelCommit: b.spec.Commit, LabelRole: RoleMain,
	}
	cfg := &container.Config{
		Image:       b.spec.Image,
		User:        b.user.Spec,
		Env:         env,
		Labels:      labels,
		Healthcheck: &container.HealthConfig{Test: []string{"NONE"}},
		StopTimeout: ptr(int(StopGrace.Seconds())),
	}
	if b.process != "" {
		p, ok := m.Processes[b.process]
		if !ok || len(p.Command) == 0 || p.Command[0] == "" {
			return client.ContainerCreateOptions{}, fmt.Errorf("process %q has no command", b.process)
		}
		labels[LabelRole], labels[LabelProcess] = RoleProcess, b.process
		// The command is the whole argv: an empty, non-nil entrypoint clears the image's, so nothing is put in
		// front of it.
		cfg.Entrypoint = []string{}
		cfg.Cmd = append([]string(nil), p.Command...)
	}
	if b.sandbox != "" {
		labels[LabelSandbox] = b.sandbox
	}
	endpoints := map[string]*network.EndpointSettings{}
	for _, n := range b.networks {
		endpoints[n] = &network.EndpointSettings{}
	}
	return client.ContainerCreateOptions{
		Name:             b.name,
		Config:           cfg,
		HostConfig:       hardened(b.networks[0], l, tmpfs, mounts),
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: endpoints},
	}, nil
}

// dbBox is a module's managed database to create.
type dbBox struct {
	kind    dbKind
	spec    jobs.Spec
	stack   string
	sandbox string
	name    string
	network string
	auth    string // the host path of dbauth/<id>
	data    string // the host path of data/modules/<id>/db; "" for a tmpfs (the sandbox)
}

// create returns the database's configuration: the module profile where the image allows it, under its own
// numeric user, on the internal database network only, as "db".
func (b dbBox) create() client.ContainerCreateOptions {
	tmpfs := maps.Clone(b.kind.tmpfs)
	mounts := []mount.Mount{bind(b.auth, dbAuthMount, true), bind(filepath.Join(b.auth, "initdb"), dbInitMount, true)}
	if b.data == "" {
		// The size is only a cap (the memory limit bounds what is written), and MongoDB refuses to build indexes
		// with less than 500 MB free.
		tmpfs[b.kind.data] = "rw,noexec,nosuid,size=2g,mode=0700,uid=" + strconv.Itoa(b.kind.user.UID) +
			",gid=" + strconv.Itoa(b.kind.user.GID)
	} else {
		mounts = append(mounts, bind(b.data, b.kind.data, false))
	}
	labels := map[string]string{
		LabelStack: b.stack, LabelModule: b.spec.ID, LabelCommit: b.spec.Commit, LabelRole: RoleDB,
	}
	if b.sandbox != "" {
		labels[LabelSandbox] = b.sandbox
	}
	l := limits{memory: dbMemoryBytes, nanoCPUs: int64(contract.DefaultCPUs * 1e9), pids: dbPIDs}
	return client.ContainerCreateOptions{
		Name: b.name,
		Config: &container.Config{
			Image:       b.kind.image,
			User:        b.kind.user.Spec,
			Env:         append([]string(nil), b.kind.env...),
			Labels:      labels,
			StopTimeout: ptr(int(StopGrace.Seconds())),
		},
		HostConfig: hardened(b.network, l, tmpfs, mounts),
		NetworkingConfig: &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			b.network: {Aliases: []string{dbAlias}},
		}},
	}
}

// firewallBox is the one-shot firewall helper: the host's network namespace and NET_ADMIN, nothing else.
func firewallBox(name, image, stack string, args []string) client.ContainerCreateOptions {
	return client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:      image,
			User:       "0:0",
			Entrypoint: []string{FirewallCommand},
			Cmd:        args,
			Labels:     map[string]string{LabelStack: stack, LabelRole: RoleFirewall},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    network.NetworkHost,
			RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyDisabled},
			ReadonlyRootfs: true,
			Tmpfs:          map[string]string{"/run": "rw,noexec,nosuid,size=1m", mountTmp: "rw,noexec,nosuid,size=16m"},
			CapDrop:        []string{"ALL"},
			CapAdd:         []string{"NET_ADMIN", "NET_RAW"},
			SecurityOpt:    []string{"no-new-privileges:true"},
			LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "1m", "max-file": "1"}},
		},
	}
}

// dnsProbeBox is the one-shot probe on Docker's default bridge that prints the resolv.conf Docker gives the containers
// there (bridgedns.go). It reads one file: no capabilities, nobody's user, a read-only root, no restart.
func dnsProbeBox(name, image, stack string) client.ContainerCreateOptions {
	return client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image:      image,
			User:       "65534:65534",
			Entrypoint: []string{"cat"},
			Cmd:        []string{"/etc/resolv.conf"},
			Labels:     map[string]string{LabelStack: stack, LabelRole: RoleDNSProbe},
		},
		HostConfig: &container.HostConfig{
			NetworkMode:    network.NetworkBridge,
			RestartPolicy:  container.RestartPolicy{Name: container.RestartPolicyDisabled},
			ReadonlyRootfs: true,
			CapDrop:        []string{"ALL"},
			SecurityOpt:    []string{"no-new-privileges:true"},
			Resources:      container.Resources{Memory: 32 << 20, PidsLimit: ptr(int64(8))},
			LogConfig:      container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "1m", "max-file": "1"}},
		},
	}
}

func ptr[T any](v T) *T { return &v }
