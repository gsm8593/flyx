package socket

import (
	"fmt"
	"sync"
)

// Keep the guard held after a replacement is scheduled. A new process releases
// it naturally on restart; if an asynchronous restart fails, refusing further
// mutations is safer than racing a pending installer or corrupting a backup.
var agentMutationGuard sync.Mutex

func beginAgentMutation() (func(bool), error) {
	if !agentMutationGuard.TryLock() {
		return nil, fmt.Errorf("Agent 升级或回退正在进行，或已提交重启；请检查服务状态")
	}
	return func(scheduled bool) {
		if !scheduled {
			agentMutationGuard.Unlock()
		}
	}, nil
}
