// LiberationDPI: a tray app that unblocks censored sites using the cheapest
// private path that works — direct, DPI desync, Cloudflare WARP, then
// community nodes as a last resort.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/engine"
	"github.com/usamagulzar/liberationdpi/internal/fetch"
	"github.com/usamagulzar/liberationdpi/internal/icon"
	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/server"
	"github.com/usamagulzar/liberationdpi/internal/settings"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
	"github.com/usamagulzar/liberationdpi/internal/tray"
	"github.com/usamagulzar/liberationdpi/internal/update"
)

// version is set at build time with -ldflags "-X main.version=v2.0.0".
var version = "dev"

func main() {
	background := flag.Bool("background", false, "start in the tray without opening the window")
	afterUpdate := flag.Bool("after-update", false, "internal: started by the updater")
	noElevate := flag.Bool("no-elevate", false, "run without administrator rights (limited mode)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	fetch.UserAgent = "LiberationDPI/" + version

	p, err := paths.Resolve()
	if err != nil {
		fatal(err)
	}

	// One instance per user. A second launch just opens the existing window.
	first := sysx.SingleInstance("LiberationDPI")
	for i := 0; !first && *afterUpdate && i < 40; i++ {
		time.Sleep(250 * time.Millisecond) // wait for the old version to exit
		first = sysx.SingleInstance("LiberationDPI")
	}
	if !first {
		if !*background {
			if u, err := os.ReadFile(p.UIURL); err == nil {
				_ = sysx.OpenAppWindow(strings.TrimSpace(string(u)), p.UIProfile)
			}
		}
		return
	}

	// Whole-device mode and desync need admin. Relaunch through UAC once;
	// if the user declines, keep running in limited (browser-proxy) mode.
	if sysx.Supported && !sysx.IsAdmin() && !*noElevate {
		sysx.ReleaseInstance()
		args := append([]string{}, os.Args[1:]...)
		if err := sysx.Elevate(args); err == nil {
			return
		}
		if !sysx.SingleInstance("LiberationDPI") {
			return
		}
	}

	_ = sysx.JoinKillOnCloseJob() // children die with the app, even on a crash
	update.Cleanup()

	log := engine.NewLog(p.Log)
	log.Printf("LiberationDPI %s starting (admin=%v)", version, sysx.IsAdmin())
	store, err := settings.Open(p)
	if err != nil {
		fatal(err)
	}
	eng := engine.New(p, store, version, log)
	eng.Notify = tray.Notify

	exe, _ := os.Executable()
	hooks := server.Hooks{
		Quit:    tray.Quit,
		Restart: tray.Quit,
		Uninstall: func() error {
			eng.Shutdown()
			_ = sysx.SetAutostart(false, exe)
			targets := []string{p.Data}
			if sc := sysx.StartMenuShortcut(); sc != "" {
				targets = append(targets, sc)
			}
			// Remove the exe too if install.ps1 / Scoop-style folder holds it.
			if dir := filepath.Dir(exe); strings.EqualFold(filepath.Base(dir), "LiberationDPI") &&
				strings.EqualFold(filepath.Base(filepath.Dir(dir)), "Programs") {
				targets = append(targets, dir)
			}
			log.Printf("uninstalling: %v", targets)
			err := sysx.ScheduleDelete(targets)
			tray.Quit()
			return err
		},
	}
	srv, err := server.Start(eng, hooks)
	if err != nil {
		fatal(err)
	}
	_ = paths.WriteFileAtomic(p.UIURL, []byte(srv.URL), 0o600)
	if !sysx.Supported {
		fmt.Println("LiberationDPI is running. Open:", srv.URL)
	}

	// Keep the logon task in sync with the setting (and the exe's location).
	if s := store.Get(); sysx.Supported {
		if err := sysx.SetAutostart(s.Autostart, exe); err != nil {
			log.Printf("autostart: %v", err)
		}
	}

	eng.Changed = func() { tray.SetState(trayState(eng)) }
	ctx, cancel := context.WithCancel(context.Background())
	go eng.Run(ctx)

	open := func() { _ = sysx.OpenAppWindow(srv.URL, p.UIProfile) }
	if !*background {
		open()
	}
	if store.FirstRun && *background {
		tray.Notify("LiberationDPI", "Running in the tray. Click the icon to open it.", false)
	}

	err = tray.Run(tray.Handler{
		OnOpen:  open,
		Menu:    func() []tray.Item { return menu(eng) },
		OnClick: func(id int) { onMenu(eng, id, open) },
	})
	if err != nil {
		log.Printf("tray: %v", err)
	}
	cancel()
	eng.Shutdown()
	_ = os.Remove(p.UIURL)
	log.Printf("stopped")
}

const (
	idOpen = iota + 1
	idSmart
	idGlobal
	idOff
	idDesync
	idWarp
	idTun
	idQuit
	idStatus
)

func menu(e *engine.Engine) []tray.Item {
	s := e.Store.Get()
	st := e.Status()
	status := "Status: " + label(st, s)
	if n := len(st.Route); n > 0 && s.Mode != settings.ModeOff {
		status += " · " + st.Route[n-1]
	}
	return []tray.Item{
		{ID: idStatus, Label: status, Disabled: true},
		{Separator: true},
		{ID: idOpen, Label: "Open LiberationDPI"},
		{Separator: true},
		{ID: idSmart, Label: "Smart (only blocked sites)", Checked: s.Mode == settings.ModeSmart},
		{ID: idGlobal, Label: "Global (everything)", Checked: s.Mode == settings.ModeGlobal},
		{ID: idOff, Label: "Off", Checked: s.Mode == settings.ModeOff},
		{Separator: true},
		{ID: idTun, Label: "Whole-device mode", Checked: s.TUN, Disabled: !sysx.IsAdmin()},
		{ID: idDesync, Label: "DPI desync tier", Checked: s.Desync, Disabled: !st.DesyncAvailable},
		{ID: idWarp, Label: "Allow volunteer public nodes", Checked: s.PublicNodes},
		{Separator: true},
		{ID: idQuit, Label: "Quit"},
	}
}

func onMenu(e *engine.Engine, id int, open func()) {
	change := func(fn func(*settings.Settings)) {
		_, _ = e.Store.Update(func(s *settings.Settings) error { fn(s); return nil })
		_ = e.Apply(context.Background())
	}
	switch id {
	case idOpen:
		open()
	case idSmart:
		change(func(s *settings.Settings) { s.Mode = settings.ModeSmart })
	case idGlobal:
		change(func(s *settings.Settings) { s.Mode = settings.ModeGlobal })
	case idOff:
		change(func(s *settings.Settings) { s.Mode = settings.ModeOff })
	case idTun:
		change(func(s *settings.Settings) { s.TUN = !s.TUN })
	case idDesync:
		change(func(s *settings.Settings) { s.Desync = !s.Desync })
	case idWarp:
		change(func(s *settings.Settings) { s.PublicNodes = !s.PublicNodes })
	case idQuit:
		tray.Quit()
	}
}

func label(st engine.Status, s settings.Settings) string {
	if s.Mode == settings.ModeOff {
		return "Off"
	}
	switch st.Phase {
	case engine.PhaseRunning:
		if st.OnCommunity {
			return "Protected (public node)"
		}
		return "Protected"
	case engine.PhaseDegraded:
		return "Degraded"
	case engine.PhaseError:
		return "Needs attention"
	case engine.PhaseInstalling:
		return "Installing…"
	default:
		return "Starting…"
	}
}

func trayState(e *engine.Engine) tray.State {
	s := e.Store.Get()
	st := e.Status()
	c := icon.Amber
	switch {
	case s.Mode == settings.ModeOff:
		c = icon.Grey
	case st.Phase == engine.PhaseRunning && !st.OnCommunity:
		c = icon.Green
	case st.Phase == engine.PhaseError:
		c = icon.Red
	}
	mode := map[string]string{settings.ModeSmart: "Smart", settings.ModeGlobal: "Global", settings.ModeOff: "Off"}[s.Mode]
	return tray.State{Color: c, Tooltip: "LiberationDPI · " + label(st, s) + " · " + mode}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "LiberationDPI:", err)
	sysx.Alert("LiberationDPI", "LiberationDPI could not start:\n\n"+err.Error())
	os.Exit(1)
}
