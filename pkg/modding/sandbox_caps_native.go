//go:build !js

package modding

func detectSandboxCapabilities() SandboxCaps {
	return SandboxCaps{
		CanInterrupt: true,
		MemoryQuota:  true,
		WebIsolated:  false,
	}
}
