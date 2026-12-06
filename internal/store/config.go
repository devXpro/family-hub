package store

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Config says where the hub's Mongo is. The env names are shown without the hub's FH_ prefix.
type Config struct {
	// URIFile holds the connection string (it carries the credentials, so it lives in a file, never in the env).
	URIFile string `env:"MONGO_URI_FILE,required"`
	// Database is the database name inside Mongo.
	Database string `env:"MONGO_DATABASE" envDefault:"familyhub"`
	// ConnectTimeout bounds finding the server, both at start and for every operation that waits for one.
	ConnectTimeout time.Duration `env:"MONGO_CONNECT_TIMEOUT" envDefault:"10s"`
	// OpTimeout bounds one operation, or one whole transaction, whose context has no deadline of its own.
	OpTimeout time.Duration `env:"MONGO_OP_TIMEOUT" envDefault:"30s"`
}

// LoadConfig reads Config from the FH_* environment. cmd/hub may build a Config from its own settings instead.
func LoadConfig() (Config, error) {
	var c Config
	if err := env.ParseWithOptions(&c, env.Options{Prefix: "FH_"}); err != nil {
		return Config{}, fmt.Errorf("store: config: %w", err)
	}
	return c, nil
}

// withDefaults fills the fields a hand-built Config left empty.
func (c Config) withDefaults() Config {
	if c.Database == "" {
		c.Database = "familyhub"
	}
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = 10 * time.Second
	}
	if c.OpTimeout <= 0 {
		c.OpTimeout = 30 * time.Second
	}
	return c
}

// readURI reads the connection string from path.
func readURI(path string) (string, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path is the operator's own config
	if err != nil {
		return "", fmt.Errorf("store: read mongo uri file: %w", err)
	}
	uri := strings.TrimSpace(string(b))
	if uri == "" {
		return "", fmt.Errorf("store: mongo uri file %s is empty", path)
	}
	return uri, nil
}
