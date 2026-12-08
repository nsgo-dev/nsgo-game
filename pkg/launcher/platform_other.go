//go:build js || wasm

package launcher

type processManager struct{}

func newProcessManager() *processManager { return &processManager{} }

func (pm *processManager) StopAll() {}

func defaultHooks(_ *processManager, _ string) Hooks {
	return Hooks{}
}
