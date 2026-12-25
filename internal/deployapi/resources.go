package deployapi

import "time"

// The resources of the hub ⇄ deployer API, for the superadmin's «Ресурсы» page (DESIGN.md §8.7): GET /v1/resources is
// the memory and CPU of the machine and of every container of the hub, sampled live; GET /v1/resources/disk is the
// disk, measured every few minutes; POST /v1/disk/clean is a job that removes what the hub no longer needs (dangling
// images, old unused images of its own services, unused module images beyond the current and the previous one, and
// Docker's unused build cache), never data, volumes or anything a rollback needs. The resources feature adds these
// types and changes none of the package's others.

// Container groups and roles of Resources.
const (
	GroupCore   = "core"   // the hub's own: its compose services, the module builder, the tunnels
	GroupModule = "module" // a module's containers, by its id

	RoleMain    = "main"    // a module's main container
	RoleProcess = "process" // one of a module's processes (Process names it)
	RoleDB      = "db"      // a module's managed database
	RoleWorker  = "worker"  // a worker of a module (Worker is its id)
	RoleTunnel  = "tunnel"  // a tunnel daemon (Tunnel names it)
	RoleBuilder = "builder" // the module builder (BuildKit)
	RoleService = "service" // a compose service of the hub's own stack (Service names it: hub, mongo, deployer, …)
)

// Resources is GET /v1/resources: the machine and every container of the hub, from the latest sample.
type Resources struct {
	SampledAt time.Time `json:"sampled_at"`
	// IntervalS is the sampling interval in seconds now: short while the resources are being watched, longer otherwise.
	IntervalS  int                  `json:"interval_s"`
	Host       HostResources        `json:"host"`
	Containers []ContainerResources `json:"containers"`
}

// HostResources is the whole machine. Memory is in bytes; CPU is a percentage of the whole machine (all its cores
// together are 100).
type HostResources struct {
	CPUs     int     `json:"cpus"`
	MemTotal uint64  `json:"mem_total"`
	MemUsed  uint64  `json:"mem_used"` // MemTotal − MemAvailable of /proc/meminfo
	CPU      float64 `json:"cpu"`
}

// ContainerResources is one container of the hub. Mem is what it holds without the droppable file cache (cgroup
// memory.current − (file − shmem): tmpfs and /dev/shm count), MemCache that cache (file − shmem), MemLimit its own limit; CPU is a percentage of the whole machine.
type ContainerResources struct {
	Name      string    `json:"name"`
	Group     string    `json:"group"` // GroupCore or GroupModule
	Module    string    `json:"module,omitempty"`
	Role      string    `json:"role"`
	Process   string    `json:"process,omitempty"`
	Worker    string    `json:"worker,omitempty"`
	Service   string    `json:"service,omitempty"`
	Tunnel    string    `json:"tunnel,omitempty"`
	Mem       uint64    `json:"mem"`
	MemCache  uint64    `json:"mem_cache"`
	MemLimit  uint64    `json:"mem_limit"`
	CPU       float64   `json:"cpu"`
	StartedAt time.Time `json:"started_at,omitzero"`
	PeakMem1h uint64    `json:"peak_mem_1h"`
	PeakCPU1h float64   `json:"peak_cpu_1h"`
	History   *History  `json:"history,omitempty"` // only with ?history=1
}

// History is a container's last hour, oldest first, one point every StepS seconds.
type History struct {
	StepS int       `json:"step_s"`
	Mem   []uint64  `json:"mem"`
	CPU   []float64 `json:"cpu"`
}

// Items of the disk: what Disk.Core, Disk.Reclaimable and CleanResult name.
const (
	ItemBuildCache       = "build_cache"        // Docker's build cache of the whole server, shared by every build on it
	ItemBuilderCache     = "builder_cache"      // the module builder's state
	ItemImagesDangling   = "images_dangling"    // untagged module images no container uses (the hub's labels only)
	ItemImagesStack      = "images_stack"       // the hub's compose services' images in use, and the newest unused one each (rollback)
	ItemImagesStackOld   = "images_stack_old"   // older unused images of the hub's compose services
	ItemImagesDB         = "images_db"          // the managed databases' images
	ItemImagesBuilder    = "images_builder"     // the module builder's image
	ItemImagesModulesOld = "images_modules_old" // module images beyond the current and the previous one
	ItemDataHub          = "data_hub"           // the hub's own data: its database, the deployer's state
	ItemFiles            = "files"              // the stack folder's other files
)

// Disk is GET /v1/resources/disk, in bytes.
type Disk struct {
	MeasuredAt  time.Time    `json:"measured_at"`
	Disk        DiskTotals   `json:"disk"`
	Kinds       DiskKinds    `json:"kinds"`
	Modules     []ModuleDisk `json:"modules"`
	Core        []DiskItem   `json:"core"`
	Reclaimable Reclaimable  `json:"reclaimable"`
	Clean       DiskClean    `json:"clean"`
}

// DiskClean is the clean job's state: the id of the clean job that runs (else empty), and the last clean that
// finished, which is where its result is read (a job's own log stays a log for people).
type DiskClean struct {
	Job  string     `json:"job,omitempty"`
	Last *CleanDone `json:"last,omitempty"`
}

// CleanDone is a finished clean: when it ended and what it removed.
type CleanDone struct {
	At time.Time `json:"at"`
	CleanResult
}

// DiskTotals is the file system of the stack folder: Reserved is what only root may use (statfs Bfree − Bavail).
type DiskTotals struct {
	Total    uint64 `json:"total"`
	Used     uint64 `json:"used"`
	Free     uint64 `json:"free"`
	Reserved uint64 `json:"reserved"`
}

// DiskKinds is the hub's disk by kind; their sum is the hub's total.
type DiskKinds struct {
	BuildCache uint64 `json:"build_cache"` // Docker's build cache (the whole server's) and the module builder's state
	Images     uint64 `json:"images"`      // every image of the hub, shared layers counted once
	Data       uint64 `json:"data"`        // the modules' and the hub's data and databases
	Files      uint64 `json:"files"`       // the stack folder's other files
}

// ModuleDisk is one module: its images (ImageVersions of them, shared layers once), its database's folder and its
// files' folder.
type ModuleDisk struct {
	Module        string `json:"module"`
	Image         uint64 `json:"image"`
	ImageVersions int    `json:"image_versions"`
	DB            uint64 `json:"db"`
	Files         uint64 `json:"files"`
}

// DiskItem is an amount of one Item*.
type DiskItem struct {
	Item  string `json:"item"`
	Bytes uint64 `json:"bytes"`
}

// Reclaimable is what POST /v1/disk/clean would remove now.
type Reclaimable struct {
	Total uint64     `json:"total"`
	Items []DiskItem `json:"items"`
}

// CleanResult is what a clean removed (DiskClean.Last).
type CleanResult struct {
	Freed uint64     `json:"freed"`
	Items []DiskItem `json:"items"`
}
