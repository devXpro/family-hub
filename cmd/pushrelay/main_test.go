package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/devXpro/family-hub/internal/pushrelay"
)

func writeKey(t *testing.T, mode os.FileMode) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "apns.p8")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600))
	require.NoError(t, os.Chmod(path, mode))
	return path
}

func TestLoadConfig(t *testing.T) {
	base := map[string]string{"PUSHRELAY_APNS_KEY_FILE": "/secrets/apns.p8", "PUSHRELAY_APNS_KEY_ID": "ABCDE12345",
		"PUSHRELAY_APNS_TEAM_ID": "TEAM123456"}
	s, err := loadConfig(base)
	require.NoError(t, err)
	require.Equal(t, ":8080", s.listen)
	require.Equal(t, pushrelay.DefaultTopics, s.topics)
	require.Equal(t, []string{pushrelay.EnvProduction}, s.envs, "production only, unless the operator says so")
	require.Empty(t, s.proxies)

	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		m[k] = v
		return m
	}
	s, err = loadConfig(with("PUSHRELAY_TOPICS", " com.example.app, com.example.app.voip ,"))
	require.NoError(t, err)
	require.Equal(t, []string{"com.example.app", "com.example.app.voip"}, s.topics)
	s, err = loadConfig(with("PUSHRELAY_TRUSTED_PROXIES", "10.229.0.1/24, 2001:db8::/32"))
	require.NoError(t, err)
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("10.229.0.0/24"), netip.MustParsePrefix("2001:db8::/32")}, s.proxies)
	s, err = loadConfig(with("PUSHRELAY_ENVS", " sandbox, production,sandbox ,"))
	require.NoError(t, err)
	require.Equal(t, []string{pushrelay.EnvSandbox, pushrelay.EnvProduction}, s.envs)
	s, err = loadConfig(with("PUSHRELAY_ENVS", ""))
	require.NoError(t, err)
	require.Equal(t, []string{pushrelay.EnvProduction}, s.envs)
	s, err = loadConfig(with("PUSHRELAY_LISTEN", "127.0.0.1:9000"))
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:9000", s.listen)

	for name, environ := range map[string]map[string]string{
		"no key file":     with("PUSHRELAY_APNS_KEY_FILE", ""),
		"a bad key id":    with("PUSHRELAY_APNS_KEY_ID", "abc"),
		"no team id":      with("PUSHRELAY_APNS_TEAM_ID", ""),
		"a bad CIDR":      with("PUSHRELAY_TRUSTED_PROXIES", "10.0.0.1"),
		"a bad env":       with("PUSHRELAY_ENVS", "production,staging"),
		"nothing at all":  {},
		"a bad team id":   with("PUSHRELAY_APNS_TEAM_ID", "team123456"),
		"a short team id": with("PUSHRELAY_APNS_TEAM_ID", "TEAM"),
	} {
		_, err := loadConfig(environ)
		require.Error(t, err, name)
	}
}

// TestServe: the relay serves its paths, logs nothing of its key, and stops when told to.
func TestServe(t *testing.T) {
	path := writeKey(t, 0o400)
	s := settings{keyFile: path, keyID: "ABCDE12345", teamID: "TEAM123456", topics: []string{"com.example.app"}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	var logs bytes.Buffer
	log := zap.New(zapCore(&logs))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, s, ln, log) }()

	base := "http://" + ln.Addr().String()
	resp, err := http.Get(base + pushrelay.InfoPath)
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var info pushrelay.Info
	require.NoError(t, json.Unmarshal(raw, &info))
	require.Equal(t, pushrelay.Info{Version: "dev", Topics: []string{"com.example.app"},
		Envs: []string{pushrelay.EnvProduction}}, info)
	require.Equal(t, 0, healthcheck(ln.Addr().String(), io.Discard))

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop")
	}
	require.NotEqual(t, 0, healthcheck(ln.Addr().String(), io.Discard))
	key, _ := os.ReadFile(path) //nolint:gosec // G304: the test's own temp dir
	require.NotContains(t, logs.String(), "PRIVATE KEY")
	require.NotContains(t, logs.String(), string(key[40:80]))
}

// TestServeRefusesAKeyOpenToOthers: the key must be 0400 or 0600.
func TestServeRefusesAKeyOpenToOthers(t *testing.T) {
	s := settings{keyFile: writeKey(t, 0o644), keyID: "ABCDE12345", teamID: "TEAM123456"}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	err = serve(context.Background(), s, ln, zap.NewNop())
	require.ErrorContains(t, err, "chmod 400")
	_, err = net.Dial("tcp", ln.Addr().String())
	require.Error(t, err, "the listener is closed")
}

func TestHealthcheckOfNothing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	var out bytes.Buffer
	require.Equal(t, 1, healthcheck(addr, &out))
	require.Contains(t, out.String(), "unhealthy")
	require.Equal(t, 1, healthcheck("nonsense", io.Discard))
}

func zapCore(w io.Writer) zapcore.Core {
	return zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(w), zapcore.DebugLevel)
}
