package core

import (
	"context"

	"github.com/gin-gonic/gin"

	gk "github.com/devXpro/mcp-gatekeeper/core"

	"github.com/devXpro/family-hub/internal/deployapi"
	"github.com/devXpro/family-hub/pkg/contract"
)

// RouteRegistrar adds a package's routes to the hub's gin engine. Every HTTP package provides one to fx in the
// value group "routes" (fx.ResultTags(`group:"routes"`)); cmd/hub registers them all. The gatekeeper's packages
// serve net/http: internal/httpx mounts them on the engine.
type RouteRegistrar interface {
	RegisterRoutes(r *gin.Engine)
}

// MCPPaths are the MCP paths of the modules, /mcp/<id>: the gatekeeper's resource paths of the hub.
var MCPPaths = gk.PerResource{Prefix: "/mcp/"}

// Sessions resolves browser sessions; the gatekeeper's package auth implements it. Its checks are net/http
// middlewares: RequireViewer runs the CSRF checks of docs/DESIGN.md on writes (403 {"error":"forbidden"}), then
// 401 {"error":"no_session"} without a session, and stores the Viewer in the request context (ViewerFrom);
// RequireStepUp answers 403 {"error":"step_up_required"} without a fresh step-up. internal/httpx runs them in Gin.
type Sessions = gk.Sessions

// AccessInfo is what a valid access token stands for; its ResourceID is the module.
type AccessInfo = gk.AccessInfo

// TokenValidator checks access tokens; the gatekeeper's package oauth implements it.
type TokenValidator = gk.TokenValidator

// ModuleRegistry knows the deployed modules; internal/modules implements it.
type ModuleRegistry interface {
	// Get returns a module with its parsed manifest, or ErrNotFound.
	Get(ctx context.Context, id ModuleID) (Module, contract.Manifest, error)
	List(ctx context.Context) ([]Module, error)
	// Enabled reports whether module m is visible to account a and switched on there.
	Enabled(ctx context.Context, a AccountID, m ModuleID) (bool, error)
	// Allowed reports whether person p may use module m apart from whether m is on for p's account (Enabled): the
	// account's owner always, everyone while m is open to the whole family, otherwise the people the owner picked.
	Allowed(ctx context.Context, p Person, m ModuleID) (bool, error)
	// May reports whether person p may use module m now: Enabled for p's account and Allowed for p.
	May(ctx context.Context, p Person, m ModuleID) (bool, error)
}

// AccessWatcher hears that people of account a may no longer use module m after a change of its access: the
// notification service ends their open items of m at once.
type AccessWatcher interface {
	AccessLost(ctx context.Context, a AccountID, m ModuleID, people []PersonID)
}

// ModuleCaller makes the hub's own signed calls to a module for one account; internal/gateway implements it.
type ModuleCaller interface {
	Status(ctx context.Context, m ModuleID, v Viewer) (contract.Status, error)
	// HubStatus is Status of account a asked by the hub itself (the admin alerts), with owner, a person of a, as sub
	// and no name or role. The answer holds configured and healthy only: the detail is dropped.
	HubStatus(ctx context.Context, m ModuleID, a AccountID, owner PersonID) (contract.Status, error)
	GetSetup(ctx context.Context, m ModuleID, v Viewer) (contract.SetupState, error)
	PutSetup(ctx context.Context, m ModuleID, v Viewer, values map[string]string) (contract.SetupState, error)
	// DeleteAccount asks module m to erase everything of account a on behalf of actor; nil means it is gone.
	DeleteAccount(ctx context.Context, m ModuleID, a AccountID, actor PersonID) error
	// DeletePerson asks module m to erase everything of person p of account a (DELETE /hub/v1/person/{person}); nil
	// means it is gone.
	DeletePerson(ctx context.Context, m ModuleID, a AccountID, p PersonID) error
}

// Signer signs identity JWTs; internal/identity implements it.
type Signer interface {
	Sign(c contract.IdentityClaims) (string, error)
	// JWKS returns the public keys as an RFC 7517 JSON document.
	JWKS() []byte
}

// Deployer is the hub's view of the deployer; internal/deployclient implements it over the unix socket.
type Deployer interface {
	Modules(ctx context.Context) ([]deployapi.ModuleInfo, error)
	Module(ctx context.Context, id ModuleID) (deployapi.ModuleInfo, error)
	// Release says whether module id has an update; refresh reads its repo again instead of the read of
	// the last minute. A repo that cannot be read is the state unknown, not an error.
	Release(ctx context.Context, id ModuleID, refresh bool) (deployapi.Release, error)
	Plan(ctx context.Context, req deployapi.PlanRequest) (deployapi.PlanResponse, error)
	Deploy(ctx context.Context, id ModuleID, req deployapi.DeployRequest) (deployapi.Job, error)
	Rollback(ctx context.Context, id ModuleID) (deployapi.Job, error)
	Start(ctx context.Context, id ModuleID) (deployapi.Job, error)
	Stop(ctx context.Context, id ModuleID) (deployapi.Job, error)
	Remove(ctx context.Context, id ModuleID, wipeData bool) (deployapi.Job, error)
	SetSecrets(ctx context.Context, id ModuleID, values map[string]string) error
	Job(ctx context.Context, id string) (deployapi.Job, error)
	Allowlist(ctx context.Context) ([]string, error)
}
