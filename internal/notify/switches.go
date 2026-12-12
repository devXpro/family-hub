package notify

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
	"github.com/devXpro/family-hub/internal/modules"
	"github.com/devXpro/family-hub/pkg/contract"
)

// moduleSwitches is a module of GET /api/me/notify: its declared kinds, and a switch for each of them only.
type moduleSwitches struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Kinds []string `json:"kinds"`
	Alert *bool    `json:"alert,omitempty"`
	Call  *bool    `json:"call,omitempty"`
	// Confirm is the push of the module's confirmations (Switch.Confirm), present when the module declares confirm.
	Confirm *bool `json:"confirm,omitempty"`
}

// notifyModule is a module the viewer sees that declares notify.
type notifyModule struct {
	module core.Module
	kinds  []string
}

// seen returns the modules person p may use now (core.ModuleRegistry.May: on for their account, visible to it, and
// the owner did not leave them out) that declare a kind with a switch (alert, call, confirm), by id, with those kinds
// only.
func (s *Service) seen(ctx context.Context, p core.Person) ([]notifyModule, error) {
	mods, err := s.Registry.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []notifyModule
	for _, m := range mods {
		man, err := modules.ManifestOf(m)
		if err != nil {
			continue
		}
		kinds := slices.DeleteFunc(slices.Clone(man.Notify), func(k string) bool {
			return k != contract.NotifyAlert && k != contract.NotifyCall && k != contract.NotifyConfirm
		})
		if len(kinds) == 0 {
			continue
		}
		on, err := s.Registry.May(ctx, p, m.ID)
		if err != nil {
			return nil, err
		}
		if on {
			out = append(out, notifyModule{module: m, kinds: kinds})
		}
	}
	slices.SortFunc(out, func(x, y notifyModule) int {
		switch {
		case x.module.ID < y.module.ID:
			return -1
		case x.module.ID > y.module.ID:
			return 1
		}
		return 0
	})
	return out, nil
}

// getSwitches is GET /api/me/notify: whether the hub sends pushes, the viewer's switches of every module they may use
// that declares notify, and their devices.
func (s *Service) getSwitches(c *gin.Context) {
	v := viewer(c)
	ctx := c.Request.Context()
	mods, err := s.seen(ctx, v.Person)
	if err != nil {
		s.fail(c, err)
		return
	}
	sws, err := s.Store.ListSwitches(ctx, v.Account.ID, v.Person.ID)
	if err != nil {
		s.fail(c, err)
		return
	}
	out := []moduleSwitches{}
	for _, m := range mods {
		sw := Switch{}
		if i := slices.IndexFunc(sws, func(x Switch) bool { return x.Module == m.module.ID }); i >= 0 {
			sw = sws[i]
		}
		ms := moduleSwitches{ID: string(m.module.ID), Name: m.module.Name, Kinds: m.kinds}
		for _, k := range m.kinds {
			on := switchOn(sw, k)
			switch k {
			case contract.NotifyAlert:
				ms.Alert = &on
			case contract.NotifyCall:
				ms.Call = &on
			case contract.NotifyConfirm:
				ms.Confirm = &on
			}
		}
		out = append(out, ms)
	}
	devices, err := s.devicesOf(c, v)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"push": s.Config.On(), "modules": out, "devices": devices})
}

// putSwitch is PUT /api/me/notify/{module} {"alert": bool, "call": bool, "confirm": bool}: any of them, of the kinds
// the module declares; a module the viewer may not use (seen) is 404 not_found.
func (s *Service) putSwitch(c *gin.Context) {
	var body struct {
		Alert   *bool `json:"alert"`
		Call    *bool `json:"call"`
		Confirm *bool `json:"confirm"`
	}
	if err := decodeBody(c, &body, maxBody); err != nil {
		s.fail(c, err)
		return
	}
	v := viewer(c)
	ctx := c.Request.Context()
	mods, err := s.seen(ctx, v.Person)
	if err != nil {
		s.fail(c, err)
		return
	}
	i := slices.IndexFunc(mods, func(m notifyModule) bool { return string(m.module.ID) == c.Param("module") })
	if i < 0 {
		s.fail(c, errNotFound)
		return
	}
	kinds := mods[i].kinds
	switch {
	case body.Alert == nil && body.Call == nil && body.Confirm == nil:
		s.fail(c, invalid("give alert, call, confirm or several"))
		return
	case body.Alert != nil && !slices.Contains(kinds, contract.NotifyAlert),
		body.Call != nil && !slices.Contains(kinds, contract.NotifyCall),
		body.Confirm != nil && !slices.Contains(kinds, contract.NotifyConfirm):
		s.fail(c, invalid("the module does not send that kind"))
		return
	}
	sw, err := s.switchOf(ctx, v.Account.ID, v.Person.ID, mods[i].module.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		s.fail(c, err)
		return
	}
	if body.Alert != nil {
		sw.Alert = body.Alert
	}
	if body.Call != nil {
		sw.Call = body.Call
	}
	if body.Confirm != nil {
		sw.Confirm = body.Confirm
	}
	if err := s.Store.PutSwitch(ctx, sw); err != nil {
		s.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
