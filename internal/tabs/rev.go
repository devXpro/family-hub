package tabs

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/devXpro/family-hub/internal/core"
)

// The revisions of the tab documents (docs/CONTRACT.md, "Revisions"): every tab, row page and form the hub answers
// carries ETag "<rev>", and a request whose If-None-Match names it gets a 304 without a body. The hub keeps no copy of
// any document: it asks the module as before and compares what it would send. A rev is an HMAC under a key drawn at
// start and kept in memory only, over the person, the module, the document and the exact bytes, so a rev is never
// valid for another person or module, and cannot be checked offline against a guess of the content.

// Kinds of document a rev is of.
const (
	revTab  = "tab"
	revPage = "page"
	revForm = "form"
)

// revLen is the length of a rev: 16 bytes of the HMAC, base64url without padding.
const revLen = 22

// revDomain separates the revs' HMAC from any other use of the key.
const revDomain = "family-hub/tab-rev/1"

// newRevKey draws the key of the revs.
func newRevKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic("tabs: no randomness for the rev key: " + err.Error())
	}
	return k
}

// rev is the rev of body, a document of kind with ids in lang, as sent to viewer v for module m.
func (h *Handler) rev(v core.Viewer, m core.ModuleID, kind string, ids []string, lang string, body []byte) string {
	mac := hmac.New(sha256.New, h.revKey)
	part := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		mac.Write(n[:])
		mac.Write([]byte(s))
	}
	part(revDomain)
	part(string(v.Account.ID))
	part(string(v.Person.ID))
	part(string(m))
	part(kind)
	part(lang)
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(ids)))
	mac.Write(n[:])
	for _, id := range ids {
		part(id)
	}
	part(string(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:16])
}

// noneMatch reports whether the If-None-Match header names rev: a list of entity tags, each "<rev>" or W/"<rev>"
// (weak comparison, RFC 9110: a proxy that compresses weakens the tag). "*" is ignored.
func noneMatch(header, rev string) bool {
	for t := range strings.SplitSeq(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if len(t) == revLen+2 && t[0] == '"' && t[len(t)-1] == '"' &&
			subtle.ConstantTimeCompare([]byte(t[1:len(t)-1]), []byte(rev)) == 1 {
			return true
		}
	}
	return false
}

// marshal is what c.JSON would send for v: the bytes a rev is of.
func marshal(v any) ([]byte, error) { return json.Marshal(v) }

// writeDoc answers a document read: 200 with body and ETag "<rev>", or 304 with the ETag and no body when the
// request's If-None-Match names rev.
func writeDoc(c *gin.Context, rev string, body []byte) {
	c.Header("ETag", `"`+rev+`"`)
	if noneMatch(c.GetHeader("If-None-Match"), rev) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// serveDoc marshals doc, a document of kind with ids in lang for the request's viewer and module m, and answers it
// with writeDoc.
func (h *Handler) serveDoc(c *gin.Context, m core.ModuleID, kind string, ids []string, lang string, doc any) {
	body, err := marshal(doc)
	if err != nil {
		h.failCall(c, m, err)
		return
	}
	writeDoc(c, h.rev(viewer(c), m, kind, ids, lang, body), body)
}
