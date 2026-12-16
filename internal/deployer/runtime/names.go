package runtime

import (
	"github.com/devXpro/family-hub/internal/deployer/build"
)

// Labels the runtime sets on every container and network it creates. Containers inherit their image's labels, so
// nothing reads a label the runtime did not set itself (build.CheckImage refuses other family-hub.* labels).
const (
	LabelStack   = "family-hub.stack"   // the stack's id from runtime.json: what this deployer owns
	LabelModule  = build.LabelModule    // the module id
	LabelCommit  = build.LabelCommit    // the module commit the container runs
	LabelRole    = "family-hub.role"    // RoleMain, RoleProcess, RoleDB, RoleFirewall or RoleDNSProbe; RoleNetwork* on networks
	LabelProcess = "family-hub.process" // the process name of a RoleProcess container
	LabelSandbox = "family-hub.sandbox" // the sandbox run a container or network belongs to
)

// Roles of containers and networks.
const (
	RoleMain     = "main"
	RoleProcess  = "process"
	RoleDB       = "db"
	RoleFirewall = "firewall"
	RoleDNSProbe = "dns-probe" // reads the resolvers of Docker's default bridge for the firewall (bridgedns.go)

	roleNetModule  = "module"  // fh-mod-<id>: egress, the module and the hub
	roleNetDB      = "db"      // fh-mod-<id>-db: internal, the module and its database
	roleNetSandbox = "sandbox" // fh-sbx-<run>: internal, the module under test and the deployer
	roleNetBuild   = "build"   // BuildNetwork: egress, the modules' own BuildKit
)

// BuildNetwork is the default name (FD_BUILD_NETWORK) of the network module builds run on: the deployer's own
// BuildKit container joins it. Reconcile makes it with a /24 of the subnet pool and keeps it, so the
// firewall treats what a build runs and fetches like a module's traffic.
const BuildNetwork = "fh-build"

// dbAlias is the managed database's name on the module's database network; HUB_DB_URL points at it.
const dbAlias = "db"

// NetworkName is the module's own network, which the hub joins: the module answers at Upstream on it.
func NetworkName(id string) string { return "fh-mod-" + id }

// DBNetworkName is the internal network of the module and its managed database.
func DBNetworkName(id string) string { return "fh-mod-" + id + "-db" }

// MainName is the module's main container. Docker's DNS resolves it on NetworkName(id), which makes the upstream
// http://fh-mod-<id>:<http.port>.
func MainName(id string) string { return "fh-mod-" + id }

// ProcessName is the container of one of the module's processes. Ids and process names never hold "_", so the
// name cannot be another module's.
func ProcessName(id, process string) string { return "fh-mod-" + id + "_" + process }

// DBName is the module's managed database. Ids and process names never hold ".", so it cannot be a process's.
func DBName(id string) string { return "fh-mod-" + id + ".db" }

// sandboxName is the network and the main container of one sandbox run; sandboxDBName is its database.
func sandboxName(run string) string   { return "fh-sbx-" + run }
func sandboxDBName(run string) string { return "fh-sbx-" + run + ".db" }
