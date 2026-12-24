package app

import (
	_ "embed"
	"log"
	"runtime"

	"github.com/egoist/mygo"
)

// The app's icon in the menu bar on macOS, as the settings choose
// (appIcons), and always in the notification area on Windows and Linux.
// While it shows, closing the window leaves the music playing there, until
// the listener quits; the icon opens the window again.

// trayTemplate is the app's C, black on transparent for macOS to tint,
// at 2× of the menu bar's 18 points, as icon/main.go draws it.
//
//go:embed tray/tray-template.png
var trayTemplate []byte

// showsTray tells whether the app's icon shows in the menu bar or the
// notification area.
func showsTray(s settings) bool {
	return runtime.GOOS != "darwin" || s.AppIcon != "dock"
}

// activationPolicy is macOS's for the settings: with the icon in the menu
// bar alone ("menubar", 在程序坞中显示 off), no Dock icon, nor Command-Tab
// nor the app's menu, even with a window open; unless the menu bar icon
// could not be made (trayReady), as the Dock is then the only way back in.
func activationPolicy(s settings, trayReady bool) mygo.ActivationPolicy {
	if trayReady && s.AppIcon == "menubar" {
		return mygo.ActivationPolicyAccessory
	}
	return mygo.ActivationPolicyRegular
}

// syncDock shows or hides the Dock icon, as the settings say.
func (a *app) syncDock() {
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(activationPolicy(a.settings, a.tray != nil))
	}
}

// applyTray adds or removes the icon in the menu bar or notification area,
// as the settings say.
func (a *app) applyTray() {
	switch show := showsTray(a.settings); {
	case show && a.tray == nil:
		icon, template := trayIcon(a.thumbDark)
		menu := a.trayMenu()
		if runtime.GOOS == "windows" {
			menu = nil // Right click belongs to the independent native-UI flyout.
		}
		t, err := mygo.NewTray(mygo.TrayOptions{ID: "cloudymulti", Icon: icon, IconIsTemplate: template, ToolTip: mygo.App.Name(), Menu: menu})
		if err != nil {
			log.Println("tray:", err)
			return
		}
		// Windows' left click, where the right one opens the menu.
		t.OnClick(func() {
			a.closeTrayPopup()
			a.showMain()
		})
		t.OnAppearanceChange(func() { a.post(a.readTaskbarDark) })
		a.tray = t
		if runtime.GOOS == "windows" {
			t.OnRightClick(a.toggleTrayPopup)
		}
	case !show && a.tray != nil:
		a.closeTrayPopup()
		a.tray.Destroy()
		a.tray = nil
	}
}

// trayMenu is the icon's menu: the window, the player's controls,
// settings, updates, and quitting.
func (a *app) trayMenu() *mygo.Menu {
	run := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			fn()
			a.redraw()
		}
	}
	// In front, as from the menu bar alone, where the app may not be.
	front := func(fn func()) func() {
		return func() {
			mygo.App.Focus()
			fn()
		}
	}
	name := mygo.App.Name()
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开" + name, Click: run(a.showMain)},
		mygo.Separator(),
		{Label: "播放/暂停", Click: run(func() { a.pl.TogglePlay() })},
		{Label: "下一首", Click: run(func() { a.pl.Next() })},
		{Label: "上一首", Click: run(func() { a.pl.Prev() })},
		{Label: "喜欢/取消喜欢", Click: run(a.likeCurrent)},
		mygo.Separator(),
		{Label: "桌面歌词 开/关", Click: run(a.toggleDeskLyrics)},
		{Label: "桌面歌词 锁定/解锁", Click: run(a.toggleDeskLock)},
		{Label: "迷你窗口", Click: run(a.showMini)},
		mygo.Separator(),
		{Label: "设置…", Click: run(front(a.openSettings))},
		{Label: "检查更新…", Click: run(front(a.checkForUpdates))},
		mygo.Separator(),
		{Label: "退出" + name, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
}
