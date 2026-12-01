package server

import (
	"errors"
	"sync"
)

// Escalation represents a pending escalation from an agent to a user.
type Escalation struct {
	ID             string `json:"id"`
	SessionID      string `json:"sessionId"`
	Message        string `json:"message"`
	Response       string `json:"response,omitempty"`
	Resolved       bool   `json:"resolved"`
	TimedOut       bool   `json:"timedOut"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	// LoginURL is set for browser-login requests (request_browser_login): the
	// user is asked to log in at this URL via the remote browser.
	LoginURL string `json:"loginUrl,omitempty"`
	// SecretRequest is set for secret-registration requests (request_secret):
	// the user is asked to register a secret with this name. It never holds
	// the value.
	SecretRequest *SecretRequestInfo `json:"secretRequest,omitempty"`
	// Handoff is set for browser-handoff requests (request_browser_handoff):
	// the user is asked to continue in the agent's own tab.
	Handoff bool `json:"handoff,omitempty"`
	// HandoffTargetID is the agent tab handed over. It is resolved by the
	// server from the session when the request is created and never comes
	// from (or goes to) a client.
	HandoffTargetID string `json:"-"`
}

// Errors of PendingHandoff.
var (
	ErrEscalationNotFound   = errors.New("escalation not found")
	ErrEscalationNotPending = errors.New("escalation is no longer pending")
	ErrEscalationNoHandoff  = errors.New("escalation is not a browser handoff")
)

// SecretRequestInfo describes the secret an agent asked the user to register.
type SecretRequestInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// ProjectPath is the requesting session's project (the default scope).
	ProjectPath string `json:"projectPath,omitempty"`
}

// EscalationStore manages pending escalations with channels for blocking.
type EscalationStore struct {
	mu          sync.Mutex
	escalations map[string]*Escalation      // keyed by escalation ID
	responseCh  map[string]chan string       // keyed by escalation ID
}

func NewEscalationStore() *EscalationStore {
	return &EscalationStore{
		escalations: make(map[string]*Escalation),
		responseCh:  make(map[string]chan string),
	}
}

// Create adds a new escalation and returns a channel that will receive the user response.
func (es *EscalationStore) Create(id, sessionID, message string, timeoutSeconds int) chan string {
	return es.CreateWithLoginURL(id, sessionID, message, timeoutSeconds, "")
}

// CreateWithLoginURL is Create for a browser-login request.
func (es *EscalationStore) CreateWithLoginURL(id, sessionID, message string, timeoutSeconds int, loginURL string) chan string {
	return es.add(&Escalation{
		ID:             id,
		SessionID:      sessionID,
		Message:        message,
		TimeoutSeconds: timeoutSeconds,
		LoginURL:       loginURL,
	})
}

// CreateSecretRequest is Create for a secret-registration request.
func (es *EscalationStore) CreateSecretRequest(id, sessionID, message string, timeoutSeconds int, req SecretRequestInfo) chan string {
	return es.add(&Escalation{
		ID:             id,
		SessionID:      sessionID,
		Message:        message,
		TimeoutSeconds: timeoutSeconds,
		SecretRequest:  &req,
	})
}

// CreateHandoff is Create for a browser-handoff request on targetID.
func (es *EscalationStore) CreateHandoff(id, sessionID, message string, timeoutSeconds int, targetID string) chan string {
	return es.add(&Escalation{
		ID:              id,
		SessionID:       sessionID,
		Message:         message,
		TimeoutSeconds:  timeoutSeconds,
		Handoff:         true,
		HandoffTargetID: targetID,
	})
}

// PendingHandoff returns the session and the agent tab of an unresolved
// browser-handoff escalation. Answered, timed-out and unknown escalations,
// and escalations that hand over no tab, are refused.
func (es *EscalationStore) PendingHandoff(id string) (sessionID, targetID string, err error) {
	es.mu.Lock()
	defer es.mu.Unlock()
	esc, ok := es.escalations[id]
	switch {
	case id == "" || !ok:
		return "", "", ErrEscalationNotFound
	case esc.Resolved:
		return "", "", ErrEscalationNotPending
	case !esc.Handoff || esc.HandoffTargetID == "":
		return "", "", ErrEscalationNoHandoff
	}
	return esc.SessionID, esc.HandoffTargetID, nil
}

func (es *EscalationStore) add(esc *Escalation) chan string {
	es.mu.Lock()
	defer es.mu.Unlock()

	ch := make(chan string, 1)
	es.escalations[esc.ID] = esc
	es.responseCh[esc.ID] = ch
	return ch
}

// PendingSecretRequest returns the secret request of an unresolved escalation
// belonging to sessionID, or nil.
func (es *EscalationStore) PendingSecretRequest(id, sessionID string) *SecretRequestInfo {
	es.mu.Lock()
	defer es.mu.Unlock()
	esc, ok := es.escalations[id]
	if !ok || esc.Resolved || esc.SessionID != sessionID || esc.SecretRequest == nil {
		return nil
	}
	info := *esc.SecretRequest
	return &info
}

// Respond sends a response to a pending escalation.
func (es *EscalationStore) Respond(id, response string) bool {
	es.mu.Lock()
	defer es.mu.Unlock()

	esc, ok := es.escalations[id]
	if !ok {
		return false
	}
	esc.Response = response
	esc.Resolved = true

	ch, ok := es.responseCh[id]
	if ok {
		ch <- response
		close(ch)
		delete(es.responseCh, id)
	}
	return true
}

// Get returns an escalation by ID.
func (es *EscalationStore) Get(id string) *Escalation {
	es.mu.Lock()
	defer es.mu.Unlock()
	return es.escalations[id]
}

// GetBySession returns the most recent pending escalation for a session.
func (es *EscalationStore) GetBySession(sessionID string) *Escalation {
	es.mu.Lock()
	defer es.mu.Unlock()
	for _, esc := range es.escalations {
		if esc.SessionID == sessionID && !esc.Resolved {
			return esc
		}
	}
	return nil
}

// Pending returns a snapshot of all unresolved escalations.
func (es *EscalationStore) Pending() []Escalation {
	es.mu.Lock()
	defer es.mu.Unlock()
	var out []Escalation
	for _, esc := range es.escalations {
		if !esc.Resolved {
			out = append(out, *esc)
		}
	}
	return out
}

// MarkTimedOut marks an escalation as timed out with an auto-response.
func (es *EscalationStore) MarkTimedOut(id, autoResponse string) {
	es.mu.Lock()
	defer es.mu.Unlock()

	esc, ok := es.escalations[id]
	if !ok {
		return
	}
	esc.Response = autoResponse
	esc.Resolved = true
	esc.TimedOut = true

	// Close the response channel if it exists
	if ch, ok := es.responseCh[id]; ok {
		close(ch)
		delete(es.responseCh, id)
	}
}

// Cleanup removes resolved escalations to prevent memory leaks.
func (es *EscalationStore) Cleanup(id string) {
	es.mu.Lock()
	defer es.mu.Unlock()
	delete(es.escalations, id)
	if ch, ok := es.responseCh[id]; ok {
		close(ch)
		delete(es.responseCh, id)
	}
}
