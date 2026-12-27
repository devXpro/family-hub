package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLoadConfigAPNsSettingsWithoutTheKey: a relay with FCM whose config names APNs settings but no APNs key file (a
// dual relay that lost its key file line) refuses to start and names them; a relay for an Android app alone, with the
// APNs settings empty and the compose file's PUSHRELAY_ENVS=production, starts as before.
func TestLoadConfigAPNsSettingsWithoutTheKey(t *testing.T) {
	fcmOnly := func(k, v string) map[string]string {
		m := map[string]string{"PUSHRELAY_FCM_CREDENTIALS_FILE": "/secrets/fcm.json", //nolint:gosec // G101: a path
			"PUSHRELAY_FCM_APPS": "com.example.family_hub", "PUSHRELAY_APNS_KEY_FILE": "", "PUSHRELAY_APNS_KEY_ID": "",
			"PUSHRELAY_APNS_TEAM_ID": "", "PUSHRELAY_TOPICS": "", "PUSHRELAY_ENVS": "production"}
		if k != "" {
			m[k] = v
		}
		return m
	}
	s, err := loadConfig(fcmOnly("", ""))
	require.NoError(t, err)
	require.Empty(t, s.keyFile)
	require.Empty(t, s.topics)
	require.Empty(t, s.envs)
	for _, env := range []string{"", " production , production", " , "} {
		_, err = loadConfig(fcmOnly("PUSHRELAY_ENVS", env))
		require.NoError(t, err, "PUSHRELAY_ENVS=%q", env)
	}
	_, err = loadConfig(fcmOnly("PUSHRELAY_TOPICS", " , "))
	require.NoError(t, err)

	for k, v := range map[string]string{
		"PUSHRELAY_APNS_KEY_ID":  "ABCDE12345",
		"PUSHRELAY_APNS_TEAM_ID": "TEAM123456",
		"PUSHRELAY_TOPICS":       "com.example.app",
		"PUSHRELAY_ENVS":         "production,sandbox",
	} {
		_, err = loadConfig(fcmOnly(k, v))
		require.Error(t, err, k)
		require.Contains(t, err.Error(), k+" set without PUSHRELAY_APNS_KEY_FILE")
	}
	// The ids left behind by a lost key file line, as .env.example has them.
	lost := fcmOnly("PUSHRELAY_APNS_KEY_ID", "ABCDE12345")
	lost["PUSHRELAY_APNS_TEAM_ID"] = "TEAM123456"
	_, err = loadConfig(lost)
	require.EqualError(t, err, "config: PUSHRELAY_APNS_KEY_ID, PUSHRELAY_APNS_TEAM_ID set without "+
		"PUSHRELAY_APNS_KEY_FILE: a relay for Apple needs its key file, and one for an Android app alone leaves the "+
		"APNs settings empty")
	// Without FCM either, the old answer.
	_, err = loadConfig(map[string]string{"PUSHRELAY_APNS_KEY_ID": "ABCDE12345", "PUSHRELAY_APNS_TEAM_ID": "TEAM123456"})
	require.EqualError(t, err, "config: PUSHRELAY_APNS_KEY_FILE or PUSHRELAY_FCM_CREDENTIALS_FILE is required")
}
