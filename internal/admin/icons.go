package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// iconMaxAge is how long a browser keeps an icon fetched by its versioned URL (?v=<hash>): a year, as its bytes
// never change under that URL.
const iconMaxAge = "private, max-age=31536000, immutable"

var errNoIcon = newError(http.StatusNotFound, codeNotFound, "no such icon")

// iconChecks remembers, by content hash, which icons passed contract.ValidateIcon, so that the hub decodes each icon
// once rather than on every request. A few modules have a few icons over time; past maxIconChecks it starts over.
type iconChecks struct {
	mu sync.Mutex
	ok map[string]bool
}

const maxIconChecks = 256

func (ic *iconChecks) valid(hash string, data []byte) bool {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if v, seen := ic.ok[hash]; seen {
		return v
	}
	if ic.ok == nil || len(ic.ok) >= maxIconChecks {
		ic.ok = map[string]bool{}
	}
	v := contract.ValidateIcon(data) == nil
	ic.ok[hash] = v
	return v
}

// iconHash is the short content hash of an icon: its versioned URL and the key the web app caches it by.
func iconHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// iconOf returns module m's icon and its hash, or nil: the deployer passes only a valid icon.png on, and the hub
// checks it again before it serves it, so a record that holds anything else counts as having no icon.
func (h *Handler) iconOf(m core.Module) ([]byte, string) {
	man, err := modules.ManifestOf(m)
	if err != nil || len(man.Icon) == 0 {
		return nil, ""
	}
	hash := iconHash(man.Icon)
	if !h.iconChecks.valid(hash, man.Icon) {
		return nil, ""
	}
	return man.Icon, hash
}

// iconVisible reports whether the viewer may see module m's tile: the module is visible to their family, or they are
// the superadmin, whose admin pages show every installed module.
func iconVisible(v core.Viewer, m core.Module) bool {
	return v.Person.Superadmin || modules.Visible(m, v.Account.ID)
}

// icons is GET /api/account/icons: {"<module id>": "<hash>"} for the modules with an icon whose tiles the viewer
// sees. A module without one is left out: the web app draws the hub's own tile for it.
func (h *Handler) icons(c *gin.Context) {
	mods, err := h.Modules.List(c.Request.Context())
	if err != nil {
		h.fail(c, err)
		return
	}
	v := viewer(c)
	out := map[core.ModuleID]string{}
	for _, m := range mods {
		if !iconVisible(v, m) {
			continue
		}
		if _, hash := h.iconOf(m); hash != "" {
			out[m.ID] = hash
		}
	}
	c.JSON(http.StatusOK, out)
}

// icon is GET /api/account/icons/{id}: the module's icon.png, under the same rule as icons; 404 for a module the
// viewer does not see, as for one that does not exist or has no icon. With ?v= equal to the icon's hash the answer
// may be kept for good (the URL changes with the icon); without it, or with an old hash, it is not stored.
func (h *Handler) icon(c *gin.Context) {
	id := core.ModuleID(c.Param("id"))
	if !modules.ValidID(id) {
		h.fail(c, errNoIcon)
		return
	}
	m, err := h.Store.Modules().Get(c.Request.Context(), id)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		h.fail(c, err)
		return
	}
	var data []byte
	var hash string
	if err == nil && iconVisible(viewer(c), m) {
		data, hash = h.iconOf(m)
	}
	if data == nil { // the same answer for a module that is hidden, missing or without an icon
		h.fail(c, errNoIcon)
		return
	}
	if c.Query("v") == hash {
		c.Header("Cache-Control", iconMaxAge)
	}
	c.Data(http.StatusOK, "image/png", data)
}
