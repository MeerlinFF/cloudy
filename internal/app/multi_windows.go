package app

import "golang.org/x/sys/windows"

// Profile creation happens before the MyGo event loop. A GUI subsystem
// executable has no console, so present an actionable error at this point.
func init() {
	multiStartupAlert = func(detail string) {
		text, _ := windows.UTF16PtrFromString(detail)
		title, _ := windows.UTF16PtrFromString("Cloudy Multi P3 启动失败")
		_, _ = windows.MessageBox(0, text, title, windows.MB_ICONERROR|windows.MB_OK|windows.MB_SETFOREGROUND)
	}
}
