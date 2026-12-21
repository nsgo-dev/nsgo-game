//go:build js

package modding

import sjs "syscall/js"

func detectSandboxCapabilities() SandboxCaps {
	g := sjs.Global()
	return SandboxCaps{
		CanInterrupt: false,
		MemoryQuota:  false,
		WebIsolated:  g.Get("document").Truthy() && g.Get("MessageChannel").Truthy(),
	}
}
