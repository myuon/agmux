package session

// BridgeEstimate is what agmux currently believes about a session from its
// stream: the stored status and the context size of the latest main-thread
// assistant message (0 if unknown). Recorded next to claude_bridge events
// (#1016) so the two can be compared.
type BridgeEstimate struct {
	Status        Status
	ContextTokens int64
	// HasProcess is false when this Manager has no stream process for the
	// session (ContextTokens is then 0).
	HasProcess bool
}

// ClaudeBridgeEstimate returns the current estimate for id. It never spawns
// or touches a process.
func (m *Manager) ClaudeBridgeEstimate(id string) (BridgeEstimate, error) {
	s, err := m.Get(id)
	if err != nil {
		return BridgeEstimate{}, err
	}
	est := BridgeEstimate{Status: s.Status}
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()
	if ok {
		est.HasProcess = true
		est.ContextTokens = sp.LastContextTokens()
	}
	return est, nil
}
