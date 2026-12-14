package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
	"github.com/fyre-project/fyre-bubbletea/pkg/showcase"
)

func main() {
	os.Exit(run())
}

func run() int {
	var (
		routeFlag        = flag.String("route", "/counter", "Initial showcase route (e.g. /counter, /vss, /charts)")
		dumpFlag         = flag.Bool("dump", false, "Headless deterministic render mode (print frame to stdout and exit 0)")
		ansiFlag         = flag.Bool("ansi", false, "Preserve ANSI color escape sequences in --dump mode")
		colsFlag         = flag.Int("cols", 120, "Terminal columns for --dump mode")
		rowsFlag         = flag.Int("rows", 36, "Terminal rows for --dump mode")
		targetFlag       = flag.String("target", "", "Simulated terminal target preset: desktop|narrow|ssh|mono|light")
		devtoolsFlag     = flag.Bool("devtools", false, "Start local HTTP/JSON-RPC/MCP DevTools server")
		devtoolsPortFlag = flag.Int("devtools-port", 0, "TCP port for --devtools server (0 = ephemeral localhost port)")
	)
	flag.Parse()

	colsProvided := false
	rowsProvided := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "cols":
			colsProvided = true
		case "rows":
			rowsProvided = true
		}
	})

	var profile fyrebridge.ClientProfile
	if *dumpFlag {
		profile = fyrebridge.DefaultClientProfile()
		profile.Cols = *colsFlag
		profile.Rows = *rowsFlag
		if profile.Cols < 85 {
			profile.Target = fyrebridge.TargetNarrow
		}
	} else {
		profile = fyrebridge.DetectClientProfile()
	}

	route := strings.TrimSpace(*routeFlag)
	if route == "" {
		route = "/counter"
	}
	if !strings.HasPrefix(route, "/") {
		route = "/" + route
	}

	ctrl, err := showcase.NewShowcaseController(profile, route)
	if err != nil && ctrl == nil {
		fmt.Fprintf(os.Stderr, "fyre-bubbletea: failed to initialize showcase: %v\n", err)
		return 1
	}
	defer ctrl.Close()

	if *devtoolsFlag {
		port := *devtoolsPortFlag
		if port < 0 || port > 65535 {
			fmt.Fprintf(os.Stderr, "fyre-bubbletea: invalid --devtools-port %d\n", port)
			return 1
		}
		dtInfo, dtErr := ctrl.Engine.StartDevTools(fyrebridge.DevToolsOptions{
			Enabled:   true,
			Host:      "127.0.0.1",
			Port:      uint16(port),
			EnableMCP: true,
		})
		if dtErr != nil {
			fmt.Fprintf(os.Stderr, "fyre-bubbletea: failed to start devtools: %v\n", dtErr)
			return 1
		}
		defer ctrl.Engine.StopDevTools()
		fmt.Fprintf(os.Stderr, "fyre-bubbletea: devtools listening on %s (MCP: %s)\n", dtInfo.FrontendURL, dtInfo.MCPURL)
	}

	if preset := strings.TrimSpace(*targetFlag); preset != "" {
		if err := ctrl.ApplyTargetPreset(preset); err != nil {
			fmt.Fprintf(os.Stderr, "fyre-bubbletea: target preset %q failed: %v\n", preset, err)
			return 1
		}
		if strings.EqualFold(preset, "narrow") && !colsProvided && !rowsProvided {
			*colsFlag = 64
			*rowsFlag = 22
		}
	}

	// Ensure profile reflects explicit --cols/--rows in --dump mode even when --target was applied.
	if *dumpFlag && (colsProvided || rowsProvided) {
		p := ctrl.Engine.Profile()
		if colsProvided {
			p.Cols = *colsFlag
		}
		if rowsProvided {
			p.Rows = *rowsFlag
		}
		_ = ctrl.Engine.SyncClientProfile(p)
		_ = ctrl.Engine.Reload(ctrl.Session.ID)
	}

	cols := *colsFlag
	rows := *rowsFlag
	if !*dumpFlag {
		if ctrl.Engine.Profile().Cols > 0 {
			cols = ctrl.Engine.Profile().Cols
		}
		if ctrl.Engine.Profile().Rows > 0 {
			rows = ctrl.Engine.Profile().Rows
		}
	}

	model := showcase.NewAppModel(ctrl, route, cols, rows)

	if *dumpFlag {
		out := model.RenderHeadless(cols, rows, !*ansiFlag)
		fmt.Println(out)
		return 0
	}

	prog := tea.NewProgram(model)
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "fyre-bubbletea: runtime error: %v\n", err)
		return 1
	}
	return 0
}
