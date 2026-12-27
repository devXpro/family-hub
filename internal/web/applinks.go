package web

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"strings"

	"github.com/devXpro/family-hub/internal/core"
)

// The names of the meta tags that hand the app-link settings to the SPA.
const (
	MetaAppScheme   = "fh-app-scheme"
	MetaAppStoreURL = "fh-app-store-url"
	MetaAppName     = "fh-app-name"
	// MetaAppAndroid is "on" when the app the scheme opens also runs on Android (core.AppLinks.Android); only with a
	// scheme, since that is all the web offers on Android.
	MetaAppAndroid = "fh-app-android"
)

const indexName = "index.html"

// appMeta is the head of index.html for links: the settings for the SPA and the Smart App Banner. "" when none is
// set.
func appMeta(links core.AppLinks) string {
	var b strings.Builder
	meta := func(name, content string) {
		fmt.Fprintf(&b, `<meta name="%s" content="%s" />`, name, html.EscapeString(content))
	}
	if links.Scheme != "" {
		meta(MetaAppScheme, links.Scheme)
	}
	if links.AppStoreURL != "" {
		meta(MetaAppStoreURL, links.AppStoreURL)
		meta("apple-itunes-app", "app-id="+links.AppStoreID())
	}
	if links.Name != "" {
		meta(MetaAppName, links.Name)
	}
	if links.Android && links.Scheme != "" {
		meta(MetaAppAndroid, "on")
	}
	return b.String()
}

// withAppLinks is fsys with appMeta(links) at the end of index.html's head. fsys itself without a setting or without
// index.html (a hub not built: its pages answer 503).
func withAppLinks(fsys fs.FS, links core.AppLinks) (fs.FS, error) {
	meta := appMeta(links)
	if meta == "" {
		return fsys, nil
	}
	index, err := fs.ReadFile(fsys, indexName)
	if errors.Is(err, fs.ErrNotExist) {
		return fsys, nil
	}
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	at := bytes.Index(index, []byte("</head>"))
	if at < 0 {
		return nil, errors.New("web: index.html has no </head> for the app links' meta tags")
	}
	patched := make([]byte, 0, len(index)+len(meta))
	patched = append(append(append(patched, index[:at]...), meta...), index[at:]...)
	return indexFS{FS: fsys, index: patched}, nil
}

// indexFS is an fs.FS whose index.html is another one.
type indexFS struct {
	fs.FS
	index []byte
}

func (f indexFS) Open(name string) (fs.File, error) {
	if name != indexName {
		return f.FS.Open(name)
	}
	orig, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := orig.Stat()
	_ = orig.Close()
	if err != nil {
		return nil, err
	}
	return &indexFile{Reader: bytes.NewReader(f.index), info: sizedInfo{FileInfo: info, size: int64(len(f.index))}},
		nil
}

func (f indexFS) ReadFile(name string) ([]byte, error) {
	if name != indexName {
		return fs.ReadFile(f.FS, name)
	}
	return bytes.Clone(f.index), nil
}

type indexFile struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f *indexFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *indexFile) Close() error               { return nil }

type sizedInfo struct {
	fs.FileInfo
	size int64
}

func (i sizedInfo) Size() int64 { return i.size }
