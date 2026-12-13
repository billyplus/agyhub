//go:build !headless_test

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"agyhub/internal/protocol"
)

type hubWindowEntry struct {
	nodeID  string
	title   string
	urlHash string
	win     *application.WebviewWindow
}

func hashTargetURL(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// RunApp launches the Wails v3 AgyHub Desktop application (main console window,
// multi-window Hub manager, and native system tray).
func RunApp(baseDir string, uiFS fs.FS) error {
	mgr, err := NewManager(baseDir, uiFS)
	if err != nil {
		return err
	}

	var (
		app        *application.App
		mainWin    *application.WebviewWindow
		tray       *application.SystemTray
		winMu      sync.Mutex
		hubWindows = make(map[string]*hubWindowEntry)
	)

	showMain := func() {
		if mainWin == nil {
			return
		}
		mainWin.Show()
		mainWin.Restore()
		mainWin.Focus()
	}

	listHubWindows := func() []HubWindowInfo {
		winMu.Lock()
		defer winMu.Unlock()
		out := make([]HubWindowInfo, 0, len(hubWindows))
		for _, entry := range hubWindows {
			out = append(out, HubWindowInfo{
				NodeID: entry.nodeID,
				Title:  entry.title,
			})
		}
		return out
	}

	focusHubWindow := func(nodeID string) bool {
		if nodeID == "" || nodeID == "main" {
			showMain()
			return true
		}
		winMu.Lock()
		entry, ok := hubWindows[nodeID]
		winMu.Unlock()
		if !ok || entry.win == nil {
			return false
		}
		entry.win.Show()
		entry.win.Restore()
		entry.win.Focus()
		return true
	}

	closeHubWindow := func(nodeID string) bool {
		winMu.Lock()
		entry, ok := hubWindows[nodeID]
		winMu.Unlock()
		if !ok || entry.win == nil {
			return false
		}
		entry.win.Close()
		return true
	}

	var openHubWindow func(nodeID, nodeName, targetURL string, inApp bool) error

	app = application.New(application.Options{
		Name:        "AgyHub",
		Description: "Antigravity CLI Hub Multi-Host Manager",
		Icon:        AppIconPNG(),
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
		},
		OnShutdown: func() {
			mgr.Shutdown()
		},
	})

	openHubWindow = func(nodeID, nodeName, targetURL string, inApp bool) error {
		if !inApp {
			return app.Browser.OpenURL(targetURL)
		}
		if nodeName == "" {
			nodeName = nodeID
		}
		title := fmt.Sprintf("AgyHub Hub · %s", nodeName)

		targetHash := hashTargetURL(targetURL)

		winMu.Lock()
		if existing, ok := hubWindows[nodeID]; ok && existing.win != nil {
			if existing.urlHash != targetHash {
				existing.urlHash = targetHash
				existing.win.SetURL(targetURL)
			}
			if existing.title != title {
				existing.title = title
				existing.win.SetTitle(title)
			}
			win := existing.win
			winMu.Unlock()
			win.Show()
			win.Restore()
			win.Focus()
			return nil
		}
		winMu.Unlock()

		win := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name:      "hub-" + nodeID,
			Title:     title,
			Width:     1240,
			Height:    800,
			MinWidth:  800,
			MinHeight: 560,
			URL:       targetURL,
			BackgroundColour: application.RGBA{
				Red: 15, Green: 23, Blue: 42, Alpha: 255,
			},
		})

		winMu.Lock()
		hubWindows[nodeID] = &hubWindowEntry{
			nodeID:  nodeID,
			title:   title,
			urlHash: targetHash,
			win:     win,
		}
		winMu.Unlock()

		win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			winMu.Lock()
			delete(hubWindows, nodeID)
			winMu.Unlock()
		})
		win.Show()
		win.Focus()
		return nil
	}

	mainWin = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "main",
		Title:     "AgyHub — Antigravity Hub",
		Width:     1280,
		Height:    820,
		MinWidth:  940,
		MinHeight: 620,
		URL:       mgr.BridgeURL(),
		BackgroundColour: application.RGBA{
			Red: 15, Green: 23, Blue: 42, Alpha: 255,
		},
	})

	var forceQuit bool
	quitApp := func() {
		forceQuit = true
		app.Quit()
	}

	mainWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if forceQuit {
			return
		}
		if mgr.Config().MinimizeToTray {
			e.Cancel()
			mainWin.Hide()
			return
		}
		forceQuit = true
		app.Quit()
	})

	rebuildTrayMenu := func(nodes []protocol.NodeInfo, statusText string) {
		if tray == nil {
			return
		}
		menu := app.NewMenu()

		onlineCount := 0
		runningCount := 0
		for _, n := range nodes {
			if n.Online {
				onlineCount++
				if n.Status == protocol.StatusRunning {
					runningCount++
				}
			}
		}

		header := fmt.Sprintf("AgyHub · %s (%d 在线 / %d 运行)", statusText, onlineCount, runningCount)
		menu.Add(header).SetEnabled(false)
		menu.Add("打开主控制台").OnClick(func(_ *application.Context) {
			showMain()
		})
		menu.AddSeparator()

		if len(nodes) == 0 {
			menu.Add("暂无已接入节点").SetEnabled(false)
		} else {
			menu.Add("节点快捷打开 Hub").SetEnabled(false)
			for _, n := range nodes {
				node := n
				prefix := "○"
				if node.Online && node.Status == protocol.StatusRunning {
					prefix = "●"
				} else if node.Online {
					prefix = "◐"
				}
				label := fmt.Sprintf("%s %s (%s)", prefix, node.Name, node.Status)
				item := menu.Add(label)
				canOpen := node.Online && node.Status == protocol.StatusRunning && node.HasHubToken &&
					(node.AccessMode != protocol.AccessTunnel || (node.TunnelConnected && node.TunnelPort > 0))
				item.SetEnabled(canOpen)
				if canOpen {
					item.OnClick(func(_ *application.Context) {
						go func() {
							openURL, err := mgr.ResolveOpenURL(node.ID)
							if err != nil {
								log.Printf("[desktop] tray open-url failed for %s: %v", node.ID, err)
								return
							}
							if err := openHubWindow(node.ID, node.Name, openURL, mgr.Config().OpenHubInApp); err != nil {
								log.Printf("[desktop] tray open hub window failed for %s: %v", node.ID, err)
							}
						}()
					})
				}
			}
		}

		menu.AddSeparator()
		cfg := mgr.Config()
		if cfg.Mode == ModeLocal {
			menu.Add("当前模式: 本机作为 Server").SetEnabled(false)
		} else {
			menu.Add("当前模式: 连接远程 Server").SetEnabled(false)
		}
		inAppItem := menu.AddCheckbox("在应用内独立窗口打开 Hub", cfg.OpenHubInApp)
		inAppItem.OnClick(func(_ *application.Context) {
			next := mgr.Config()
			next.OpenHubInApp = !next.OpenHubInApp
			_, _ = mgr.ApplyConfig(next)
		})

		menu.AddSeparator()
		menu.Add("退出 AgyHub").OnClick(func(_ *application.Context) {
			quitApp()
		})

		tray.SetTooltip(fmt.Sprintf("AgyHub — %s (%d 在线)", statusText, onlineCount))
		tray.SetMenu(menu)
	}

	tray = app.SystemTray.New()
	tray.SetIcon(TrayIconPNG())
	tray.SetTooltip("AgyHub — Antigravity Hub")
	tray.OnClick(func() {
		showMain()
	})
	tray.OnDoubleClick(func() {
		showMain()
	})

	mgr.SetHooks(Hooks{
		OnNodesChanged:   rebuildTrayMenu,
		OnOpenHub:        openHubWindow,
		OnListHubWindows: listHubWindows,
		OnFocusHubWindow: focusHubWindow,
		OnCloseHubWindow: closeHubWindow,
		OnQuit:           quitApp,
	})

	// Initial empty tray menu before nodes start populating.
	rebuildTrayMenu(nil, "启动中")
	mgr.Start()

	return app.Run()
}
