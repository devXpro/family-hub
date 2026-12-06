package source

// Test-only options: they exist only in test builds, so production can never fetch anything but https.

// WithLocalRepos serves repos from fixture directories under root ("<root>/<host>/<owner>/<name>") over file://.
func WithLocalRepos(root string) Option { return func(f *Fetcher) { f.local = root } }

// WithMaxBytes lowers the size cap.
func WithMaxBytes(n int64) Option { return func(f *Fetcher) { f.maxBytes = n } }

// WithMaxFiles lowers the cap on the number of files.
func WithMaxFiles(n int) Option { return func(f *Fetcher) { f.maxFiles = n } }
