package runtime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/devXpro/family-hub/internal/deployer/jobs"
	"github.com/devXpro/family-hub/pkg/contract"
)

// The managed databases, pinned to the digests of their indexes on 2026-11-20. Update them on
// purpose.
const (
	MongoImage    = "mongo:8.0@sha256:479e85ced54ffb8a40dade1dcde2da2a9ae858515b9415e9cc54bfb8f0575d01"
	PostgresImage = "postgres:17-alpine@sha256:526f86d93c6ea08fd3f1fe5605650cacc781b2c6013169a0ad8f42c7d3d84f32"
)

// Inside a database container.
const (
	dbAuthMount   = "/run/db"                     // dbauth/<id>: the passwords, read-only
	dbInitMount   = "/docker-entrypoint-initdb.d" // dbauth/<id>/initdb: the init script, read-only
	dbRootFile    = "root-password"               // the database's administrator: never handed to the module
	dbModuleFile  = "module-password"             // the module's own user, as HUB_DB_URL holds it
	dbModuleUser  = "hub"
	dbMemoryBytes = 1 << 30
	dbPIDs        = 512
)

// dbKind is how one kind of managed database runs.
type dbKind struct {
	image  string
	port   int               // where it listens, on its network
	user   user              // the image's own database user
	data   string            // where its files live
	tmpfs  map[string]string // writable places besides /tmp, on a read-only root
	env    []string
	init   string // the init file's name in /docker-entrypoint-initdb.d
	script string // what the image's entrypoint runs from it on the first start, with an empty data directory
	url    func(password string) string
}

// mongoInit creates the module's user: it may create and drop databases and their indexes, never administer users
// or the cluster. The image's entrypoint sources it while its temporary mongod runs without --auth, and provides
// "${mongo[@]}" and _js_escape.
const mongoInit = `# Written by the family hub's deployer.
_fh_password="$(cat ` + dbAuthMount + `/` + dbModuleFile + `)"
"${mongo[@]}" admin <<EOJS
db.createUser({
  user: '` + dbModuleUser + `',
  pwd: $(_js_escape "$_fh_password"),
  roles: [ { role: 'readWriteAnyDatabase', db: 'admin' }, { role: 'dbAdminAnyDatabase', db: 'admin' } ]
})
EOJS
unset _fh_password
`

// postgresInit creates the module's role: it may create databases and owns "hub", but is no superuser. The image's
// entrypoint runs a .sql file with psql as the superuser, which needs only read access to it (a .sh file would be
// executed rather than sourced whenever it looks executable).
const postgresInit = `-- Written by the family hub's deployer.
\set fh_password ` + "`cat " + dbAuthMount + "/" + dbModuleFile + "`" + `
CREATE ROLE ` + dbModuleUser + ` LOGIN CREATEDB PASSWORD :'fh_password';
ALTER DATABASE hub OWNER TO ` + dbModuleUser + `;
`

var dbKinds = map[string]dbKind{
	contract.DatabaseMongo: {
		image: MongoImage,
		port:  27017,
		user:  user{UID: 999, GID: 999, Spec: "999:999"},
		data:  "/data/db",
		tmpfs: map[string]string{"/data/configdb": "rw,noexec,nosuid,size=16m,uid=999,gid=999,mode=0700"},
		// --auth is on only while the root user's variables are set, so they are set on every start. HOME keeps
		// the shell's files out of the data directory.
		env: []string{
			"MONGO_INITDB_ROOT_USERNAME=root",
			"MONGO_INITDB_ROOT_PASSWORD_FILE=" + dbAuthMount + "/" + dbRootFile,
			"HOME=/tmp",
		},
		init:   "10-family-hub.sh", // always sourced by this image's entrypoint
		script: mongoInit,
		url: func(p string) string {
			return "mongodb://" + dbModuleUser + ":" + p + "@" + dbAlias + ":27017/?authSource=admin"
		},
	},
	contract.DatabasePostgres: {
		image: PostgresImage,
		port:  5432,
		user:  user{UID: 70, GID: 70, Spec: "70:70"},
		data:  "/var/lib/postgresql/data",
		tmpfs: map[string]string{"/var/run/postgresql": "rw,noexec,nosuid,size=1m,uid=70,gid=70,mode=0775"},
		env: []string{
			"POSTGRES_PASSWORD_FILE=" + dbAuthMount + "/" + dbRootFile,
			"POSTGRES_DB=hub",
			"PGDATA=/var/lib/postgresql/data",
		},
		init:   "10-family-hub.sql",
		script: postgresInit,
		url: func(p string) string {
			return "postgres://" + dbModuleUser + ":" + p + "@" + dbAlias + ":5432/hub?sslmode=disable"
		},
	},
}

// dbPoll is how often waitDatabase tries again (a tenth of DBReadyTimeout when that is shorter), and dbDialBudget how
// long one try may take.
const (
	dbPoll       = time.Second
	dbDialBudget = 2 * time.Second
)

// waitDatabase waits until the database container name accepts a TCP connection on its kind's port, on network, as
// the module reaches it; only then may the module start. A module may ask its database once at start and exit when
// that fails, and a first start initializes the database before it serves: the images' entrypoints create the users
// and run the init script on a server that listens on no network address, so a connection is accepted only once that
// is done and the database itself runs. On a slow CPU (a small shared VPS, a Raspberry Pi, an emulated one) that takes
// a minute or more. A database that stops meanwhile, or does not accept within DBReadyTimeout, is an error that says
// so; the database's output is never shown.
func (h *Host) waitDatabase(ctx context.Context, network, name string, kind dbKind) error {
	leave, err := h.join(ctx, network)
	if err != nil {
		return err
	}
	defer leave()
	wctx, cancel := context.WithTimeout(ctx, h.cfg.DBReadyTimeout)
	defer cancel()
	poll := min(dbPoll, h.cfg.DBReadyTimeout/10)
	addr := net.JoinHostPort(name, strconv.Itoa(kind.port))
	for {
		res, err := h.docker.ContainerInspect(wctx, name, client.ContainerInspectOptions{})
		switch {
		case err != nil && wctx.Err() == nil:
			return fmt.Errorf("inspect %s: %w", name, err)
		case err == nil && res.Container.State != nil && !res.Container.State.Running && !res.Container.State.Restarting:
			return fmt.Errorf("the database %s %s before it accepted connections", name,
				h.howStopped(ctx, name, int64(res.Container.State.ExitCode)))
		}
		if h.dialOnce(wctx, addr) {
			return nil
		}
		select {
		case <-wctx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("the database %s did not accept connections within %s (docker logs %s says why)", name,
				h.cfg.DBReadyTimeout, name)
		case <-time.After(poll):
		}
	}
}

// dbAccepts tells whether module m's database accepts a connection now: one try of waitDatabase's.
func (h *Host) dbAccepts(ctx context.Context, m jobs.Spec) bool {
	leave, err := h.join(ctx, DBNetworkName(m.ID))
	if err != nil {
		return false
	}
	defer leave()
	return h.dialOnce(ctx, net.JoinHostPort(DBName(m.ID), strconv.Itoa(dbKinds[m.Manifest.Storage.Database].port)))
}

// dialOnce tells whether addr accepts a TCP connection within dbDialBudget.
func (h *Host) dialOnce(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, dbDialBudget)
	defer cancel()
	conn, err := h.cfg.Dial(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// databaseFiles makes the credentials of the module's database once:
//   - HUB_DB_URL in the module's secrets, 0400 and u's: the module's own user, never the administrator;
//   - data/deployer/dbauth/<id>: the administrator's password, the module user's password and the init script,
//     the database user's;
//   - data/modules/<id>/db, 0700 and the database user's.
//
// HUB_DB_URL is the source of the module's password. A missing one next to existing database files is an error:
// the database would refuse a new password.
func (h *Host) databaseFiles(kindName, id string, u user) error {
	kind, ok := dbKinds[kindName]
	if !ok {
		return fmt.Errorf("unknown database %q", kindName)
	}
	dbDir := h.local(rel(dirModules, id, "db"))
	if err := ensureDir(dbDir, kind.user); err != nil {
		return err
	}
	if err := chownTree(dbDir, kind.user); err != nil {
		return err
	}
	secrets := h.local(rel(dirSecrets, id))
	raw, err := readSecret(secrets, contract.SecretDBURL)
	if err != nil {
		return err
	}
	var password string
	if raw != nil {
		password, err = urlPassword(string(raw), kind)
		if err != nil {
			if !isEmptyDir(dbDir) {
				return fmt.Errorf("%s does not fit the module's %s database: %w", contract.SecretDBURL, kindName, err)
			}
			raw = nil // the database kind changed and its files are empty: start over
		}
	}
	if raw == nil {
		if !isEmptyDir(dbDir) {
			return fmt.Errorf("%s is missing while %s holds a database: restore it, or remove the module with its data",
				rel(dirSecrets, id, contract.SecretDBURL), rel(dirModules, id, "db"))
		}
		password = newPassword()
		if err := writeSecret(secrets, contract.SecretDBURL, []byte(kind.url(password)), u); err != nil {
			return err
		}
	}
	return writeDBAuth(h.local(rel(dirDBSecrets, id)), kind, password)
}

// writeDBAuth writes what the database container mounts: the administrator's password (made once), the module
// user's password and the init script.
func writeDBAuth(dir string, kind dbKind, modulePassword string) error {
	if err := ensureDir(dir, kind.user); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, dbRootFile)); err != nil {
		if err := writeDBFile(dir, dbRootFile, []byte(newPassword()), kind.user, 0o400); err != nil {
			return err
		}
	}
	if err := writeDBFile(dir, dbModuleFile, []byte(modulePassword), kind.user, 0o400); err != nil {
		return err
	}
	initDir := filepath.Join(dir, "initdb")
	if err := ensureDir(initDir, kind.user); err != nil {
		return err
	}
	entries, err := os.ReadDir(initDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() != kind.init {
			if err := os.Remove(filepath.Join(initDir, e.Name())); err != nil {
				return err // another kind's init file
			}
		}
	}
	return writeDBFile(initDir, kind.init, []byte(kind.script), kind.user, 0o400)
}

// writeDBFile replaces dir/name like writeSecret, for the database's own files.
func writeDBFile(dir, name string, data []byte, u user, mode os.FileMode) error {
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if err := chown(tmp.Name(), u); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// urlPassword returns the module user's password from a HUB_DB_URL of kind.
func urlPassword(raw string, kind dbKind) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("not a URL")
	}
	want, _ := url.Parse(kind.url("x"))
	p, ok := u.User.Password()
	if u.Scheme != want.Scheme || u.User.Username() != dbModuleUser || !ok || p == "" {
		return "", fmt.Errorf("not a %s URL of the module's user", want.Scheme)
	}
	return p, nil
}
