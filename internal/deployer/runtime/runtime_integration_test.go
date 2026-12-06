//go:build integration

package runtime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/devXpro/family-hub/pkg/contract"
)

// The profile of §5.8, enforced: what Docker was told, and what the process inside can and cannot do.
func TestIntegrationProfile(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	id := moduleID("t42p")
	spec := e.probeSpec(id, []string{"serve", ":8080", "--version", "v1"}, func(m *contract.Manifest) {
		m.Storage.Volume = true
		m.Secrets = []string{"API_KEY", "UNSET_ONE"}
		m.Limits = contract.Limits{Memory: "256m", CPUs: 0.5, PIDs: 128}
		m.Processes = map[string]contract.Process{"worker": {Command: []string{"/probe", "serve", ":9090", "--version", "worker"}}}
	})
	require.NoError(t, e.rt.Reconcile(ctx, nil))
	require.NoError(t, e.rt.SetSecrets(ctx, spec, map[string]string{"API_KEY": "the-api-key-value"}))
	require.NoError(t, e.rt.Start(ctx, spec))

	main := e.inspect(MainName(id)).Container
	hc := main.HostConfig
	assert.True(t, hc.ReadonlyRootfs)
	assert.Equal(t, []string{"ALL"}, hc.CapDrop)
	assert.Empty(t, hc.CapAdd)
	assert.Contains(t, hc.SecurityOpt, "no-new-privileges:true")
	assert.False(t, hc.Privileged)
	assert.Equal(t, container.RestartPolicyDisabled, hc.RestartPolicy.Name)
	assert.Empty(t, hc.PortBindings)
	assert.False(t, hc.PublishAllPorts)
	assert.Equal(t, container.NetworkMode(NetworkName(id)), hc.NetworkMode)
	assert.Equal(t, container.IPCModePrivate, hc.IpcMode)
	assert.Empty(t, string(hc.PidMode))
	assert.Empty(t, hc.Devices)
	assert.Equal(t, int64(256<<20), hc.Memory)
	assert.Equal(t, int64(5e8), hc.NanoCPUs)
	require.NotNil(t, hc.PidsLimit)
	assert.Equal(t, int64(128), *hc.PidsLimit)
	assert.Equal(t, "json-file", hc.LogConfig.Type)
	assert.Equal(t, map[string]string{"max-size": "10m", "max-file": "3"}, hc.LogConfig.Config)
	assert.Equal(t, tmpfsTmp, hc.Tmpfs["/tmp"])
	assert.Equal(t, "65532:65532", main.Config.User)
	assert.Equal(t, id, main.Config.Labels[LabelModule])
	assert.Equal(t, spec.Commit, main.Config.Labels[LabelCommit])
	assert.Equal(t, RoleMain, main.Config.Labels[LabelRole])

	var mounts []string
	for _, m := range main.Mounts {
		mounts = append(mounts, string(m.Type)+":"+m.Destination+":"+map[bool]string{true: "rw", false: "ro"}[m.RW])
	}
	slices.Sort(mounts)
	assert.Equal(t, []string{"bind:/data:rw", "bind:/run/hub:ro", "bind:/run/secrets:ro"},
		mounts, "exactly the mounts of §5.8, besides the tmpfs /tmp")
	assert.Len(t, hc.Tmpfs, 1, "only /tmp is a tmpfs")
	for _, m := range main.Mounts {
		if m.Type == mount.TypeBind {
			assert.True(t, strings.HasPrefix(m.Source, e.stack), "%s comes from the stack folder", m.Source)
		}
	}
	env := strings.Join(main.Config.Env, "\n")
	for _, want := range []string{"HUB_MODULE_ID=" + id, "HUB_ISSUER=" + testIssuer, "HUB_JWKS_FILE=/run/hub/identity.jwks",
		"HUB_SECRETS_DIR=/run/secrets", "HUB_KEK_FILE=/run/secrets/HUB_KEK", "HUB_DATA_DIR=/data"} {
		assert.Contains(t, env, want)
	}

	out, ok := e.exec(MainName(id), "/probe", "selfcheck")
	require.True(t, ok, out)
	var facts map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &facts), out)
	assert.Equal(t, "65532 65532 65532 65532", facts["Uid"], "non-root")
	assert.Equal(t, "0000000000000000", facts["CapEff"], "no capabilities")
	assert.Equal(t, "0000000000000000", facts["CapBnd"], "none to gain either")
	assert.Equal(t, "1", facts["NoNewPrivs"])
	assert.Equal(t, "2", facts["Seccomp"], "Docker's default seccomp filter")
	assert.Equal(t, "false", facts["root_writable"], "a read-only root")
	assert.Equal(t, "true", facts["tmp_writable"])
	assert.Equal(t, "false", facts["tmp_exec"], "/tmp is noexec")

	// What the module mounts is its image user's and nobody else's: on Linux it could not read it otherwise. The
	// folder that holds its data is root's, so no process of its uid on the host can swap the data for a symlink.
	img := user{UID: 65532, GID: 65532}
	e.owned(filepath.Join(e.stack, "data", "modules", id), rootUser, 0o755)
	e.owned(filepath.Join(e.stack, "data", "modules", id, "data"), img, 0o700)
	e.private(filepath.Join("data", "deployer", "secrets", id), img)

	// The module reads the deployer's copy of the hub's keys at the same path, and a new key set copied in
	// reaches it while it runs.
	hubKeys, rerr := os.ReadFile(filepath.Join(e.stack, "data", "hub", "keys", "identity.jwks"))
	require.NoError(t, rerr)
	jwks, ok := e.exec(MainName(id), "cat", "/run/hub/identity.jwks")
	require.True(t, ok, jwks)
	assert.Equal(t, string(hubKeys), jwks)
	_, next, kerr := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, kerr)
	rotated := contract.NewSigner(next).JWKS()
	require.NoError(t, os.WriteFile(filepath.Join(e.stack, "data", "hub", "keys", "identity.jwks"), rotated, 0o644)) //nolint:gosec // G306: public keys
	require.NoError(t, e.h.copyJWKS())
	jwks, ok = e.exec(MainName(id), "cat", "/run/hub/identity.jwks")
	require.True(t, ok, jwks)
	assert.Equal(t, string(rotated), jwks, "a rotation needs no restart")

	secret, ok := e.exec(MainName(id), "cat", "/run/secrets/API_KEY")
	require.True(t, ok, secret)
	assert.Equal(t, "the-api-key-value", secret)
	_, ok = e.exec(MainName(id), "test", "-e", "/run/secrets/UNSET_ONE")
	assert.False(t, ok, "an unset secret is absent")
	kek, ok := e.exec(MainName(id), "cat", "/run/secrets/HUB_KEK")
	require.True(t, ok)
	assert.Len(t, strings.TrimSpace(kek), 44, "32 bytes in base64")
	_, ok = e.exec(MainName(id), "touch", "/data/kept")
	assert.True(t, ok, "/data is writable")
	_, ok = e.exec(MainName(id), "touch", "/run/secrets/x")
	assert.False(t, ok, "the secrets are read-only")

	// The process runs exactly its command: the image's ENTRYPOINT is not put in front of it.
	proc := e.inspect(ProcessName(id, "worker")).Container
	assert.Equal(t, "/probe", proc.Path)
	assert.Equal(t, []string{"serve", ":9090", "--version", "worker"}, proc.Args)
	assert.Equal(t, RoleProcess, proc.Config.Labels[LabelRole])
	assert.Equal(t, "worker", proc.Config.Labels[LabelProcess])
	assert.True(t, proc.HostConfig.ReadonlyRootfs)

	// The hub reaches the module at its upstream on fh-mod-<id>.
	got, ok := e.hubGet("http://" + MainName(id) + ":8080/")
	require.True(t, ok, got)
	assert.Equal(t, "version v1", got)

	// A second start leaves the running containers alone.
	require.NoError(t, e.rt.Start(ctx, spec))
	assert.Equal(t, main.ID, e.inspect(MainName(id)).Container.ID)

	// Stop, then remove with the data.
	require.NoError(t, e.rt.Stop(ctx, spec))
	assert.False(t, e.inspect(MainName(id)).Container.State.Running)
	assert.False(t, e.inspect(ProcessName(id, "worker")).Container.State.Running)
	require.NoError(t, e.rt.Remove(ctx, spec, true))
	for _, name := range []string{MainName(id), ProcessName(id, "worker")} {
		_, err := dockerAPI.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
		assert.Error(t, err, "%s is gone", name)
	}
	_, err := dockerAPI.NetworkInspect(ctx, NetworkName(id), client.NetworkInspectOptions{})
	assert.Error(t, err, "the network is gone")
	hubNets := e.inspect(e.hub).Container.NetworkSettings.Networks
	assert.NotContains(t, hubNets, NetworkName(id), "the hub left the module's network")
	for _, dir := range []string{"data/modules/" + id, "data/deployer/secrets/" + id} {
		_, err := os.Stat(filepath.Join(e.stack, dir))
		assert.True(t, os.IsNotExist(err), "%s is wiped", dir)
	}
	_ = context.Background
	_ = time.Second
}
