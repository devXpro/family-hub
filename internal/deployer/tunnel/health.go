package tunnel

import "time"

// Health is a tunnel's state from its latest handshake (zero: none yet): up while it is at most HandshakeMaxAge
// old; without one since the tunnel was built (applied), applying for grace and down after; down when it is older.
func Health(now, applied, handshake time.Time, grace time.Duration) string {
	switch {
	case !handshake.IsZero() && now.Sub(handshake) <= HandshakeMaxAge:
		return StateUp
	case (handshake.IsZero() || handshake.Before(applied)) && now.Sub(applied) < grace:
		return StateApplying
	default:
		return StateDown
	}
}

// NextVia is where a route's rule sends its traffic next, from its kill switch, its tunnel's state and where it
// sends it now (cur, "" for a route without a rule yet). With the kill switch on, always the tunnel. With it off, the
// tunnel while the tunnel is up, direct once it is down or broken, and back to the tunnel only with a fresh handshake:
// a route that went direct stays direct while its tunnel is applying again.
func NextVia(killSwitch bool, state, cur string) string {
	if killSwitch {
		return ViaTunnel
	}
	switch state {
	case StateUp:
		return ViaTunnel
	case StateApplying:
		if cur == ViaDirect {
			return ViaDirect
		}
		return ViaTunnel
	default:
		return ViaDirect
	}
}

// RouteState is a route's state as GET /v1/tunnels shows it, for a route whose source runs: where its rule sends the
// traffic and how its tunnel is.
func RouteState(via, tunnelState string) string {
	switch {
	case via == ViaDirect:
		return RouteDirect
	case via != ViaTunnel:
		return RoutePending
	case tunnelState == StateUp || tunnelState == StateApplying:
		return RouteTunnel
	default:
		return RouteBlocked
	}
}
