package deployapi

import "time"

// The workers of the hub ⇄ deployer API (docs/SECURITY.md, "Workers"): POST /v1/workers starts one, DELETE
// /v1/workers/{id} stops and removes one (idempotent), GET /v1/workers lists them. The workers feature adds these
// types and changes none of the package's others.

// WorkerRoute is a worker's egress route in the route format of the tunnel state (PUT /v1/tunnels): its source is
// {"worker": "<id>"}, Tunnel is "hub" or "f-<16 hex>", and KillSwitch and LAN as resolved by the hub. A worker
// without one (nil) goes direct, as its module does. Once the tunnel state is merged its own route type takes this
// one's place; the JSON stays the same.
type WorkerRoute struct {
	Source     WorkerRouteSource `json:"source"`
	Tunnel     string            `json:"tunnel"`
	KillSwitch bool              `json:"kill_switch"`
	LAN        bool              `json:"lan"`
}

// WorkerRouteSource is what a route applies to: every container of a module, or one worker.
type WorkerRouteSource struct {
	Module string `json:"module,omitempty"`
	Worker string `json:"worker,omitempty"`
}

// WorkerRequest is POST /v1/workers: start worker ID, of the kind Worker of module Module, from the module's current
// image. The deployer answers once the container has started.
type WorkerRequest struct {
	Module string `json:"module"`
	Worker string `json:"worker"`
	ID     string `json:"id"` // w-<16 hex>, made by the hub
	// Account is the family's account id hashed (16 hex), for the container's label: the raw id never lands on the
	// host.
	Account string `json:"account"`
	// Token is the worker's HUB_WORKER_TOKEN: the deployer puts it in the container's environment and keeps no copy.
	// It is never logged.
	Token string       `json:"token"`
	Route *WorkerRoute `json:"route,omitempty"`
}

// WorkerStarted is the answer of POST /v1/workers (201).
type WorkerStarted struct {
	IP string `json:"ip"` // the worker's fixed address, in .128-.254 of its module's /24
}

// WorkerInfo is one worker of GET /v1/workers: every worker container of the stack, also one the deployer is about
// to remove.
type WorkerInfo struct {
	ID        string    `json:"id"`
	Module    string    `json:"module"`
	Worker    string    `json:"worker"`
	Account   string    `json:"account"` // the hash of WorkerRequest.Account
	IP        string    `json:"ip,omitempty"`
	State     string    `json:"state"` // the container's: running, paused (the firewall is down), exited, ...
	StartedAt time.Time `json:"started_at,omitzero"`
}
