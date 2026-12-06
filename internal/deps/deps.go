//go:build tools

// Package deps pins the modules the hub depends on, so go.mod and go.sum stay complete. It is built only with
// the `tools` tag.
package deps

import (
	_ "github.com/caarlos0/env/v11"
	_ "github.com/descope/virtualwebauthn"
	_ "github.com/gin-gonic/gin"
	_ "github.com/go-webauthn/webauthn/webauthn"
	_ "github.com/golang-jwt/jwt/v5"
	_ "github.com/moby/moby/api/types/container"
	_ "github.com/moby/moby/client"
	_ "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "github.com/stretchr/testify/require"
	_ "go.mongodb.org/mongo-driver/v2/mongo"
	_ "go.uber.org/fx"
	_ "go.uber.org/zap"
	_ "go.yaml.in/yaml/v3"
)
