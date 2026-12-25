package socket

import (
	"errors"
	"os"
	"strings"
)

const remoteAgentUpdateDisabledReason = "remote_agent_updates_disabled"

var errRemoteAgentUpdateDisabled = errors.New("远程 Agent 升级和回退已被 FLYX_DISABLE_REMOTE_AGENT_UPDATES 禁用")

// FLYX_DISABLE_REMOTE_AGENT_UPDATES is a local defense independent of panel
// configuration and download origin. Unset preserves legacy behavior; when
// set, only "0" or "false" permits commands. Empty and invalid values deny.
// Configure the service/container environment and restart; in-flight work is
// not cancelled. This does not govern local installation or kernel updates.
func remoteAgentUpdatesDisabled() bool {
	value, set := os.LookupEnv("FLYX_DISABLE_REMOTE_AGENT_UPDATES")
	if !set {
		return false
	}
	value = strings.TrimSpace(value)
	return value != "0" && !strings.EqualFold(value, "false")
}
