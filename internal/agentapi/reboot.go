package agentapi

import "time"

// RebootRequest is POST /v1/host/reboot. Reason is only logged by the agent.
type RebootRequest struct {
	Reason string `json:"reason,omitempty"`
}

// RebootResult is the agent's answer to a reboot request.
type RebootResult struct {
	// AlreadyPending is set when the transient unit from an earlier request is
	// still waiting, so no second one was scheduled.
	AlreadyPending bool `json:"already_pending"`
	// RebootRequired is the host's /var/run/reboot-required flag when asked.
	RebootRequired bool `json:"reboot_required"`
	// ScheduledAt is when the reboot was scheduled (UTC); the host goes down
	// DelaySeconds later.
	ScheduledAt  time.Time `json:"scheduled_at"`
	DelaySeconds int       `json:"delay_seconds"`
}
