package gateway

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/devXpro/family-hub/internal/core"
)

// An answer that the gateway forwards, an event stream or any other (a long download, chunked lines), stays open as
// long as the caller and the module keep it; the access check ran when the call came in. While it is open the gateway
// checks again, every Options.AccessRecheck, that its access still holds, and cuts the answer only when it does not:
// the call's token or its grant was revoked, its person is gone, disabled, past their term or moved to another
// account, or the module is off or hidden for the account or the person was left out of it (ModuleRegistry.May). The
// first check comes one period in, so a short answer costs nothing. A client whose stream ends reconnects, and that
// request meets the full check. A token that merely reached its end of life cuts nothing: a client refreshes it, and
// a healthy stream outlives it.

const defaultAccessRecheck = time.Minute

// Grants reads the OAuth records behind an access token; core.OAuthStore implements it.
type Grants interface {
	GetToken(ctx context.Context, hash []byte) (core.Token, error)
	GetGrant(ctx context.Context, id core.GrantID) (core.Grant, error)
}

// streamAccess is what a call of the MCP door or the app API was let through with.
type streamAccess struct {
	token   []byte // the sha256 of the access token
	grant   core.GrantID
	person  core.PersonID
	account core.AccountID
	module  core.ModuleID
}

// accessOf is the access a request that mcpguard let through stands on.
func accessOf(r *http.Request, info core.AccessInfo) *streamAccess {
	return &streamAccess{token: tokenHash(r), grant: info.GrantID, person: info.PersonID, account: info.AccountID,
		module: info.ResourceID}
}

// tokenHash is the sha256 of the request's bearer token, read as mcpguard reads it, or nil.
func tokenHash(r *http.Request) []byte {
	scheme, cred, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	cred = strings.TrimSpace(cred)
	if !ok || !strings.EqualFold(scheme, "Bearer") || cred == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(cred))
	return sum[:]
}

// accessEnded is the cause of a stream the gateway cut: what no longer holds.
type accessEnded struct{ what string }

func (a accessEnded) Error() string { return "the stream's access ended: " + a.what }

// What a re-check finds gone.
const (
	endedToken  = "token"
	endedGrant  = "grant"
	endedPerson = "person"
	endedModule = "module"
)

// watchAccess re-checks a's access every AccessRecheck until ctx ends or stop is called, and cuts ctx (cut, with an
// accessEnded cause) once the access no longer holds. A failure of the hub's own services keeps the stream; the next
// round tries again.
func (g *Gateway) watchAccess(ctx context.Context, cut context.CancelCauseFunc, a *streamAccess,
	fields []zap.Field) (stop func()) {
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(g.recheck)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-tick.C:
			}
			what, err := g.accessGone(ctx, a)
			switch {
			case err != nil:
				if ctx.Err() == nil {
					g.log.Warn("an open stream's access could not be checked; it stays open",
						append(fields, zap.Error(err))...)
				}
			case what != "":
				g.log.Info("an open stream is cut: its access ended", append(fields, zap.String("ended", what))...)
				cut(accessEnded{what: what})
				return
			}
		}
	}()
	return func() { close(done) }
}

// accessGone returns what of a's access no longer holds (endedToken, endedGrant, endedPerson or endedModule), or ""
// while all of it does. A token that is not found any more was swept after its end of life, which cuts nothing.
func (g *Gateway) accessGone(ctx context.Context, a *streamAccess) (string, error) {
	t, err := g.deps.Grants.GetToken(ctx, a.token)
	switch {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return "", err
	case t.RevokedAt != nil:
		return endedToken, nil
	}
	gr, err := g.deps.Grants.GetGrant(ctx, a.grant)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return endedGrant, nil
	case err != nil:
		return "", err
	case gr.RevokedAt != nil:
		return endedGrant, nil
	}
	p, err := g.deps.People.Get(ctx, a.person)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return endedPerson, nil
	case err != nil:
		return "", err
	case p.AccountID != a.account, !p.Active(g.deps.Now()):
		return endedPerson, nil
	}
	may, err := g.deps.Modules.May(ctx, p, a.module)
	switch {
	case err != nil:
		return "", err
	case !may:
		return endedModule, nil
	}
	return "", nil
}
