package gateway

import (
	"mime"
	"net/http"
	"regexp"
	"strings"
)

// A module's answer is served from the hub's own origin, so a type that a browser renders or runs would be a page, a
// script or a style sheet of the hub. Such an answer goes out as a download instead: application/octet-stream with
// Content-Disposition: attachment. A family still gets the file (a teacher's .html or .svg attachment, say), and no
// browser renders or runs it. The security headers of every answer (begin) stay as they are.
const (
	downloadType        = "application/octet-stream"
	downloadDisposition = "attachment"
)

// What passiveAnswer reports in place of a type it cannot name.
const (
	typeMissing    = "none"
	typeSeveral    = "several"
	typeUnparsable = "unparsable"
)

// mediaTypePattern is a media type of RFC 6838's restricted names, as mime.ParseMediaType returns it (lower case).
var mediaTypePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,126}/[a-z0-9][a-z0-9!#$&^_.+-]{0,126}$`)

// passiveAnswer makes the answer whose headers the gateway is about to send (h) one that a browser can only save, or
// show as data. It sets Content-Type to downloadType and Content-Disposition to attachment when the module's type is
// active (activeType) or stands for no type, when there is more than one Content-Type, when the one there does not
// parse in full, or when there is none on an answer that may have a body, which Go's server would sniff. It returns
// the type it replaced, for the log (the media type, or typeMissing, typeSeveral or typeUnparsable), and false when it
// changed nothing.
func passiveAnswer(h http.Header, status int, contentLength int64) (string, bool) {
	var replaced string
	vals := h.Values("Content-Type")
	switch {
	case len(vals) == 0:
		if contentLength == 0 || status == http.StatusNoContent || status == http.StatusNotModified {
			return "", false
		}
		replaced = typeMissing
	case len(vals) > 1:
		replaced = typeSeveral
	default:
		mt, _, err := mime.ParseMediaType(vals[0])
		switch {
		case err != nil || !mediaTypePattern.MatchString(mt):
			replaced = typeUnparsable
		case activeType(mt) || mt == "unknown/unknown" || mt == "application/unknown":
			replaced = mt
		default:
			return "", false
		}
	}
	h.Set("Content-Type", downloadType)
	h.Set("Content-Disposition", downloadDisposition)
	return replaced, true
}

// activeType reports whether a browser renders or runs media type mt (lower case, no parameters): HTML, every XML type
// (text/xml, application/xml and any +xml, such as XHTML and SVG), XSLT, CSS, every JavaScript type, and the
// multipart type that replaces a page part by part.
func activeType(mt string) bool {
	switch mt {
	case "text/html", "text/xml", "application/xml", "text/xsl", "text/css", "multipart/x-mixed-replace":
		return true
	}
	return strings.HasSuffix(mt, "+xml") ||
		strings.Contains(mt, "javascript") || strings.Contains(mt, "ecmascript") ||
		strings.Contains(mt, "jscript") || strings.Contains(mt, "livescript")
}
