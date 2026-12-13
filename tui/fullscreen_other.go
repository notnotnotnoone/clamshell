//go:build !windows

package tui

func setTerminalFullscreen(enter bool) bool {
	return false
}
