package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebubbletea"
)

type starterModel struct {
	engine     *fyrebubbletea.Engine
	session    *fyrebubbletea.TabSession
	width      int
	height     int
	lastRender fyrebubbletea.RenderResult
}

var _ tea.Model = (*starterModel)(nil)

func (m *starterModel) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.engine.WaitImageLoadedCmd())
}

func (m *starterModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case fyrebubbletea.ImageLoadedMsg:
		return m, m.engine.WaitImageLoadedCmd()

	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		p := m.engine.Profile()
		p.Cols, p.Rows = m.width, m.height
		_ = m.engine.SyncClientProfile(p)

	case tea.BackgroundColorMsg, tea.ColorProfileMsg, tea.KeyboardEnhancementsMsg:
		if next, changed := fyrebubbletea.ApplyTerminalMessage(m.engine.Profile(), msg); changed {
			_ = m.engine.SyncClientProfile(next)
		}

	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "tab":
			m.engine.FocusNext(m.session.ID)
		case "shift+tab":
			m.engine.FocusPrev(m.session.ID)
		case "enter", "space":
			_ = m.engine.ActivateFocused(m.session.ID)
		}

	case tea.MouseClickMsg:
		mouse := msg.Mouse()
		if mouse.Button == tea.MouseLeft {
			if hit, ok := m.lastRender.HitTest(mouse.X, mouse.Y); ok {
				_ = m.engine.ClickHit(m.session.ID, hit, mouse.X-hit.X)
			}
		}

	case tea.MouseMotionMsg:
		mouse := msg.Mouse()
		var hovered fyrebridge.NodeID
		if hit, ok := m.lastRender.HitTest(mouse.X, mouse.Y); ok {
			hovered = hit.NodeID
		}
		_ = m.engine.SetHover(m.session.ID, hovered)
	}
	return m, nil
}

func (m *starterModel) View() tea.View {
	m.lastRender = fyrebubbletea.RenderSession(m.engine, m.session, m.width, m.height, 0)
	v := tea.NewView(m.lastRender.Content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.KeyboardEnhancements.ReportEventTypes = true
	v.WindowTitle = "Fyre Bubble Tea Starter"
	return v
}

func main() {
	dump := flag.Bool("dump", false, "Render one headless frame to stdout and exit")
	cols := flag.Int("cols", 80, "Viewport width in columns")
	rows := flag.Int("rows", 20, "Viewport height in rows")
	flag.Parse()

	profile := fyrebridge.DefaultClientProfile()
	if !*dump {
		profile = fyrebridge.DetectClientProfile()
	}
	profile.Cols, profile.Rows = *cols, *rows

	host := fyrebridge.NewLocalVMLMockHost()
	defer host.Close()
	host.RegisterStylesheet("/starter.vss", fyrebridge.VSSMediaType, `
		.starter-card {
			Border("rounded");
			BorderForeground(#7C6EF6);
			Padding(1, 2);
		}
	`)

	engine := fyrebubbletea.NewEngine(host, profile)
	defer engine.Close()

	// Register a custom element with descriptor metadata (published in DialectManifest).
	_ = engine.Elements.RegisterElement("StatusPill", fyrebubbletea.ElementDescriptor{
		TagName:            "StatusPill",
		ObservedAttributes: []string{"tone"},
		DefaultARIARole:    "status",
	}, func(node *fyrebridge.SubtreeNode, _ *fyrebubbletea.RenderContext, _ int) string {
		label := strings.TrimSpace(node.TextContent())
		if label == "" {
			label = "ONLINE"
		}
		return lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			Foreground(lipgloss.Color("#042F2E")).
			Background(lipgloss.Color("#34D399")).
			Render("● " + label)
	})

	count := 0
	host.RegisterRoute("/", func(_ fyrebridge.ClientProfile) string {
		return fmt.Sprintf(`<!doctype bubbletea+vml>
<vml>
  <head>
    <title>Fyre Bubble Tea Starter</title>
    <link rel="stylesheet" href="/starter.vss" type="text/bubbletea+vss"/>
  </head>
  <body>
    <Card class="starter-card" title="Fyre Bubble Tea Starter">
      <VStack spacing="1">
        <HStack spacing="2">
          <StatusPill tone="ok">CRANE READY</StatusPill>
          <Text>Clicks:</Text>
          <Text id="starter-count" variant="title">%d</Text>
        </HStack>
        <Text variant="muted">Press Tab/Enter or click the button below. Press q to quit.</Text>
        <HStack spacing="2">
          <Button id="btn-inc" variant="primary">Increment +1</Button>
          <Button id="btn-reset" variant="secondary">Reset</Button>
        </HStack>
      </VStack>
    </Card>
  </body>
</vml>`, count)
	})

	var sess *fyrebubbletea.TabSession
	unsub := host.OnInput(func(tabID fyrebridge.TabID, ev fyrebridge.InputEvent) {
		act, ok := ev.(fyrebridge.ActivateEvent)
		if !ok || sess == nil || tabID != sess.ID {
			return
		}
		node := sess.Store.Node(act.NodeID)
		if node == nil {
			return
		}
		domID, _ := node.Attr("id")
		switch domID {
		case "btn-inc":
			count++
		case "btn-reset":
			count = 0
		default:
			return
		}
		if el := sess.Store.FindByAttrID("starter-count"); el != nil && len(el.Children) > 0 {
			_, _ = host.EmitOps(tabID, []fyrebridge.RenderOp{
				fyrebridge.SetTextOp{NodeID: el.Children[0].ID, Text: fmt.Sprintf("%d", count)},
			})
		}
	})
	defer unsub()

	var err error
	sess, err = engine.CreateTab("/")
	if err != nil {
		fmt.Fprintf(os.Stderr, "fyre-starter: %v\n", err)
		os.Exit(1)
	}
	engine.FocusNext(sess.ID)

	if *dump {
		res := fyrebubbletea.RenderSession(engine, sess, *cols, *rows, 0)
		fmt.Println(ansi.Strip(res.Content))
		return
	}

	m := &starterModel{engine: engine, session: sess, width: *cols, height: *rows}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "fyre-starter: %v\n", err)
		os.Exit(1)
	}
}
