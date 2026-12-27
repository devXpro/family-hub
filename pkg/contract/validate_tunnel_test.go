package contract

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTunnel: the optional tunnel section parses with its kill switch, travels as JSON (the deployer hands the
// manifest to the hub that way), and needs kill_switch once it is declared.
func TestTunnel(t *testing.T) {
	m := validManifest(t)
	assert.Nil(t, m.Tunnel, "a manifest without tunnel declares nothing")

	for _, on := range []bool{true, false} {
		yaml := validYAML + "tunnel:\n  kill_switch: false\n"
		if on {
			yaml = validYAML + "tunnel: {kill_switch: true}\n"
		}
		m, err := Parse([]byte(yaml))
		require.NoError(t, err)
		require.NotNil(t, m.Tunnel)
		require.NotNil(t, m.Tunnel.KillSwitch)
		assert.Equal(t, on, *m.Tunnel.KillSwitch)
		assert.Empty(t, Validate(m))

		raw, err := json.Marshal(m)
		require.NoError(t, err)
		var back Manifest
		require.NoError(t, json.Unmarshal(raw, &back))
		require.NotNil(t, back.Tunnel)
		assert.Equal(t, m.Tunnel, back.Tunnel)
	}

	m, err := Parse([]byte(validYAML + "tunnel: {}\n"))
	require.NoError(t, err)
	assert.Equal(t, []Problem{{Code: "tunnel.kill_switch", Field: "tunnel.kill_switch",
		Message: "must be true or false when tunnel is declared"}}, Validate(m))

	for name, yaml := range map[string]string{
		"an unknown key": "tunnel: {kill_switch: true, lan: true}\n",
		"a number":       "tunnel: {kill_switch: 1}\n",
		"not an object":  "tunnel: true\n",
	} {
		_, err := Parse([]byte(validYAML + yaml))
		assert.Error(t, err, name)
	}
}
