package runtime

import (
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

func spec(id string, edit func(*contract.Manifest)) jobs.Spec {
	m := contract.Manifest{
		Contract: 1, ID: id, Name: "Test", Version: "1",
		HTTP:  contract.HTTP{Port: 8080, Health: "/healthz", MCP: "/mcp"},
		Tools: []contract.Tool{{Name: "t", Title: "T", Access: contract.AccessRead}},
	}
	if edit != nil {
		edit(&m)
	}
	commit := strings.Repeat("a", 40)
	return jobs.Spec{ID: id, Repo: "github.com/example/x", Commit: commit, Image: "fh-mod-" + id + ":" + commit[:12], Manifest: m}
}

func box(s jobs.Spec) moduleBox {
	return moduleBox{
		spec: s, user: nonroot, issuer: "https://hub.example", stack: "stackid", name: MainName(s.ID),
		networks: []string{NetworkName(s.ID)}, hub: "/host/jwks", secrets: "/host/secrets/" + s.ID, data: "/host/data/" + s.ID,
	}
}

// The main container's configuration is the whole profile of §5.8.
func TestModuleBoxProfile(t *testing.T) {
	s := spec("notes", func(m *contract.Manifest) {
		m.Storage = contract.Storage{Volume: true, Database: contract.DatabaseMongo}
		m.Limits = contract.Limits{Memory: "1200m", CPUs: 1.5, PIDs: 512}
	})
	b := box(s)
	b.networks = append(b.networks, DBNetworkName("notes"))
	o, err := b.create()
	require.NoError(t, err)
	cfg, hc := o.Config, o.HostConfig
	assert.Equal(t, "fh-mod-notes", o.Name)
	assert.Equal(t, s.Image, cfg.Image)
	assert.Equal(t, "65532:65532", cfg.User, "the image's numeric user, explicitly")
	assert.Equal(t, map[string]string{LabelStack: "stackid", LabelModule: "notes", LabelCommit: s.Commit, LabelRole: RoleMain}, cfg.Labels)
	assert.Equal(t, []string{"NONE"}, cfg.Healthcheck.Test, "the image's own HEALTHCHECK never runs")
	assert.Equal(t, 30, *cfg.StopTimeout)
	assert.Nil(t, cfg.Entrypoint, "the main container runs the image's command")
	assert.ElementsMatch(t, []string{
		"HUB_MODULE_ID=notes", "HUB_ISSUER=https://hub.example", "HUB_JWKS_FILE=/run/hub/identity.jwks",
		"HUB_SECRETS_DIR=/run/secrets", "HUB_KEK_FILE=/run/secrets/HUB_KEK", "HUB_DATA_DIR=/data",
		"HUB_DB_URL_FILE=/run/secrets/HUB_DB_URL",
	}, cfg.Env)
	assert.Empty(t, cfg.ExposedPorts)

	assert.Equal(t, container.NetworkMode("fh-mod-notes"), hc.NetworkMode)
	assert.Equal(t, container.RestartPolicyDisabled, hc.RestartPolicy.Name, "the deployer is the only supervisor")
	assert.True(t, hc.ReadonlyRootfs)
	assert.Equal(t, map[string]string{"/tmp": "rw,noexec,nosuid,size=256m"}, hc.Tmpfs)
	assert.Equal(t, []string{"ALL"}, hc.CapDrop)
	assert.Empty(t, hc.CapAdd)
	assert.Equal(t, []string{"no-new-privileges:true"}, hc.SecurityOpt, "and Docker's default seccomp and AppArmor")
	assert.Equal(t, container.IPCModePrivate, hc.IpcMode)
	assert.Empty(t, string(hc.PidMode))
	assert.False(t, hc.Privileged)
	assert.False(t, hc.PublishAllPorts)
	assert.Empty(t, hc.PortBindings)
	assert.Empty(t, hc.Devices)
	assert.Empty(t, hc.Binds)
	assert.Equal(t, "json-file", hc.LogConfig.Type)
	assert.Equal(t, map[string]string{"max-size": "10m", "max-file": "3"}, hc.LogConfig.Config)
	assert.Equal(t, int64(1200<<20), hc.Memory)
	assert.Equal(t, int64(1200<<20), hc.MemorySwap, "no swap on top")
	assert.Equal(t, int64(1.5e9), hc.NanoCPUs)
	assert.Equal(t, int64(512), *hc.PidsLimit)
	assert.Equal(t, []mount.Mount{
		{Type: mount.TypeBind, Source: "/host/jwks", Target: "/run/hub", ReadOnly: true}, // a directory
		{Type: mount.TypeBind, Source: "/host/secrets/notes", Target: "/run/secrets", ReadOnly: true},
		{Type: mount.TypeBind, Source: "/host/data/notes", Target: "/data"},
	}, hc.Mounts, "the mounts, and nothing else")
	eps := o.NetworkingConfig.EndpointsConfig
	assert.Len(t, eps, 2)
	assert.Contains(t, eps, "fh-mod-notes")
	assert.Contains(t, eps, "fh-mod-notes-db")
}

func TestModuleBoxVariants(t *testing.T) {
	// A process runs exactly its command: the empty entrypoint clears the image's.
	s := spec("school", func(m *contract.Manifest) {
		m.Processes = map[string]contract.Process{"worker": {Command: []string{"entrypoint-sync", "school-module", "worker"}}}
	})
	b := box(s)
	b.process, b.name = "worker", ProcessName("school", "worker")
	o, err := b.create()
	require.NoError(t, err)
	assert.Equal(t, "fh-mod-school_worker", o.Name)
	assert.NotNil(t, o.Config.Entrypoint)
	assert.Empty(t, o.Config.Entrypoint)
	assert.Equal(t, []string{"entrypoint-sync", "school-module", "worker"}, o.Config.Cmd)
	assert.Equal(t, RoleProcess, o.Config.Labels[LabelRole])
	assert.Equal(t, "worker", o.Config.Labels[LabelProcess])
	assert.True(t, o.HostConfig.ReadonlyRootfs, "the same profile")
	b.process = "nope"
	_, err = b.create()
	assert.Error(t, err)

	// Without storage.volume there is no /data, unless the image declares one: then a small tmpfs, never an
	// anonymous volume.
	s = spec("plain", nil)
	o, err = box(s).create()
	require.NoError(t, err)
	assert.Len(t, o.HostConfig.Mounts, 2)
	assert.NotContains(t, o.HostConfig.Tmpfs, "/data")
	assert.False(t, slices.Contains(o.Config.Env, "HUB_DATA_DIR=/data"))
	b = box(s)
	b.volumes = map[string]struct{}{"/data": {}}
	o, err = b.create()
	require.NoError(t, err)
	assert.Contains(t, o.HostConfig.Tmpfs["/data"], "size=16m")

	// The sandbox: a fresh tmpfs /data for the image's user, and the sandbox label.
	s = spec("notes", func(m *contract.Manifest) { m.Storage.Volume = true })
	b = box(s)
	b.sandbox, b.dataTmpfs, b.data = "run1", true, ""
	o, err = b.create()
	require.NoError(t, err)
	assert.Equal(t, "rw,noexec,nosuid,size=256m,mode=0700,uid=65532,gid=65532", o.HostConfig.Tmpfs["/data"])
	assert.Equal(t, "run1", o.Config.Labels[LabelSandbox])
	assert.Len(t, o.HostConfig.Mounts, 2)

	// Limits above the caps never reach Docker.
	_, err = box(spec("big", func(m *contract.Manifest) { m.Limits.Memory = "4g" })).create()
	assert.Error(t, err)
}

func TestDBBox(t *testing.T) {
	s := spec("school", nil)
	o := dbBox{kind: dbKinds[contract.DatabaseMongo], spec: s, stack: "stackid", name: DBName("school"),
		network: DBNetworkName("school"), auth: "/host/dbauth/school", data: "/host/db/school"}.create()
	assert.Equal(t, "fh-mod-school.db", o.Name)
	assert.Equal(t, MongoImage, o.Config.Image)
	assert.Equal(t, "999:999", o.Config.User)
	assert.Contains(t, o.Config.Env, "MONGO_INITDB_ROOT_PASSWORD_FILE=/run/db/root-password")
	assert.Equal(t, RoleDB, o.Config.Labels[LabelRole])
	assert.Equal(t, container.NetworkMode("fh-mod-school-db"), o.HostConfig.NetworkMode)
	assert.Equal(t, []string{"db"}, o.NetworkingConfig.EndpointsConfig["fh-mod-school-db"].Aliases)
	assert.Len(t, o.NetworkingConfig.EndpointsConfig, 1, "the database network only")
	assert.True(t, o.HostConfig.ReadonlyRootfs)
	assert.Equal(t, []string{"ALL"}, o.HostConfig.CapDrop)
	assert.Equal(t, container.RestartPolicyDisabled, o.HostConfig.RestartPolicy.Name)
	assert.Contains(t, o.HostConfig.Tmpfs, "/data/configdb", "the image's other VOLUME is covered")
	assert.Equal(t, []mount.Mount{
		{Type: mount.TypeBind, Source: "/host/dbauth/school", Target: "/run/db", ReadOnly: true},
		{Type: mount.TypeBind, Source: "/host/dbauth/school/initdb", Target: "/docker-entrypoint-initdb.d", ReadOnly: true},
		{Type: mount.TypeBind, Source: "/host/db/school", Target: "/data/db"},
	}, o.HostConfig.Mounts)

	sb := dbBox{kind: dbKinds[contract.DatabasePostgres], spec: s, stack: "stackid", sandbox: "run1", name: sandboxDBName("run1"),
		network: sandboxName("run1"), auth: "/host/sandbox/run1/db"}.create()
	assert.Equal(t, "70:70", sb.Config.User)
	assert.Contains(t, sb.HostConfig.Tmpfs, "/var/lib/postgresql/data", "a sandbox database lives on a tmpfs")
	assert.Equal(t, "run1", sb.Config.Labels[LabelSandbox])
}

func TestFirewallBox(t *testing.T) {
	o := firewallBox("fh-firewall-x", "sha256:deployer", "stackid", []string{"apply", "--source", "10.231.0.0/16"})
	assert.Equal(t, container.NetworkMode("host"), o.HostConfig.NetworkMode)
	assert.Equal(t, []string{"ALL"}, o.HostConfig.CapDrop)
	assert.Equal(t, []string{"NET_ADMIN", "NET_RAW"}, o.HostConfig.CapAdd)
	assert.False(t, o.HostConfig.Privileged)
	assert.True(t, o.HostConfig.ReadonlyRootfs)
	assert.Equal(t, []string{FirewallCommand}, o.Config.Entrypoint)
	assert.Equal(t, []string{"apply", "--source", "10.231.0.0/16"}, o.Config.Cmd)
	assert.Equal(t, RoleFirewall, o.Config.Labels[LabelRole])
}
