// Package app implements the root Bubble Tea application model and screen routing for prism.
package app

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	ai "github.com/kyanite/ai"
	"github.com/kyanite/prism/internal/theme"
	"github.com/kyanite/prism/internal/ui"
)

// Screen represents different screens in the app
type Screen int

const (
	// ScreenMenu selects the main menu screen.
	ScreenMenu Screen = iota
	// ScreenWheel selects the color wheel explorer screen.
	ScreenWheel
	// ScreenGenerator selects the AI/harmony palette generator screen.
	ScreenGenerator
	// ScreenTheory selects the color theory reference screen.
	ScreenTheory
	// ScreenChecker selects the WCAG contrast checker screen.
	ScreenChecker
	// ScreenManager selects the saved palette manager screen.
	ScreenManager
	// ScreenSearch selects the named color search screen.
	ScreenSearch
	// ScreenHelp selects the help overlay screen.
	ScreenHelp
)

// Model is the root Bubble Tea model
type Model struct {
	CurrentScreen Screen
	Width         int
	Height        int
	ThemeManager  *theme.Manager
	SessionID     string
	lastPalette   string
	brain         *ai.Brain

	// Screen models
	menuModel      ui.MenuModel
	wheelModel     ui.WheelModel
	generatorModel ui.GeneratorModel
	theoryModel    ui.TheoryModel
	checkerModel   ui.CheckerModel
	managerModel   ui.ManagerModel
	searchModel    ui.SearchModel

	showHelp bool
}

// NewModel creates a new root model bound to the given AI brain.
// The brain may be nil if the shared kyanite/ai Brain could not be
// initialized (e.g. NUCBox unreachable at startup). In that case the
// app continues to work offline — AI-dependent features return errors.
func NewModel(brain *ai.Brain) Model {
	themeManager := theme.NewManager()
	sessionID := fmt.Sprintf("prism-%d", time.Now().Unix())

	return Model{
		CurrentScreen:  ScreenMenu,
		ThemeManager:   themeManager,
		SessionID:      sessionID,
		brain:          brain,
		menuModel:      ui.NewMenuModel(themeManager),
		wheelModel:     ui.NewWheelModel(themeManager),
		generatorModel: ui.NewGeneratorModel(themeManager, brain),
		theoryModel:    ui.NewTheoryModel(themeManager),
		checkerModel:   ui.NewCheckerModel(themeManager),
		managerModel:   ui.NewManagerModel(themeManager),
		searchModel:    ui.NewSearchModel(themeManager),
	}
}

// LoadRecentSession attempts to load and print the most recent session.
// Best-effort: failures are silently ignored.
func (m *Model) LoadRecentSession() {
	if m.brain == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sessions, err := m.brain.GetRecentSessions(ctx, 1)
	if err != nil || len(sessions) == 0 {
		return
	}

	s := sessions[0]
	if s.Title != "" {
		fmt.Printf("Recent palettes: %s\n", s.Title)
		m.lastPalette = s.Title
	}
}

// SaveCurrentSession persists the current session state before exit.
// Best-effort: failures are silently ignored.
func (m *Model) SaveCurrentSession() {
	if m.brain == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	title := m.lastPalette
	if title == "" {
		title = fmt.Sprintf("session %s", time.Now().Format("2006-01-02"))
	}

	// Best-effort session save
	_ = m.brain.SaveSession(ctx, m.SessionID, title, nil)

	// Best-effort cross-app context for other kyanite apps
	summary := fmt.Sprintf("Used palette '%s' in prism", title)
	_ = m.brain.SaveCrossAppContext(ctx, "noise", "palette_usage", summary, 0.5)
	_ = m.brain.SaveCrossAppContext(ctx, "focus", "palette_usage", summary, 0.5)
	_ = m.brain.SaveCrossAppContext(ctx, "syntax", "palette_usage", summary, 0.5)
}

// SetLastPalette records the most recently generated/saved palette name.
func (m *Model) SetLastPalette(name string) {
	m.lastPalette = name
}

// Close releases resources held by the model.
func (m *Model) Close() {
	if m.brain != nil {
		m.brain.Close()
	}
}

// Init initializes the model
func (m Model) Init() tea.Cmd {
	return nil
}

// Update handles messages
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		next, cmd, handled := m.handleKeys(msg)
		if handled {
			return next, cmd
		}
		// Not a global shortcut: forward the key to the active screen, or
		// the menu and every screen below it would be unreachable by keyboard.
		return next.routeToScreen(msg)

	case tea.WindowSizeMsg:
		m.Width = msg.Width
		m.Height = msg.Height
		return m, nil

	case ui.NavigateMsg:
		m.CurrentScreen = Screen(msg.Screen)
		return m, nil
	}

	// Route to current screen
	return m.routeToScreen(msg)
}

// View renders the UI
func (m Model) View() string {
	if m.showHelp {
		return ui.RenderHelp(m.ThemeManager, m.Width, m.Height)
	}

	switch m.CurrentScreen {
	case ScreenMenu:
		return m.menuModel.View()
	case ScreenWheel:
		return m.wheelModel.View()
	case ScreenGenerator:
		return m.generatorModel.View()
	case ScreenTheory:
		return m.theoryModel.View()
	case ScreenChecker:
		return m.checkerModel.View()
	case ScreenManager:
		return m.managerModel.View()
	case ScreenSearch:
		return m.searchModel.View()
	case ScreenHelp:
		return ui.RenderHelp(m.ThemeManager, m.Width, m.Height)
	default:
		return "Unknown screen"
	}
}

// handleKeys handles global keyboard shortcuts. The bool reports whether the
// key was consumed; unconsumed keys are forwarded to the active screen.
func (m Model) handleKeys(msg tea.KeyMsg) (Model, tea.Cmd, bool) {
	// Global shortcuts
	switch msg.String() {
	case "ctrl+q":
		return m, tea.Quit, true

	case "ctrl+h", "?":
		m.showHelp = !m.showHelp
		return m, nil, true

	case "ctrl+shift+t":
		m.ThemeManager.NextTheme()
		return m, nil, true

	case "esc":
		if m.showHelp {
			m.showHelp = false
			return m, nil, true
		}
		if m.CurrentScreen != ScreenMenu {
			m.CurrentScreen = ScreenMenu
			return m, nil, true
		}
		return m, tea.Quit, true
	}

	// The help overlay is modal: keys must not reach the screen behind it.
	if m.showHelp {
		return m, nil, true
	}

	return m, nil, false
}

// routeToScreen routes messages to the appropriate screen model
func (m Model) routeToScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd

	switch m.CurrentScreen {
	case ScreenMenu:
		m.menuModel, cmd = m.menuModel.Update(msg)
	case ScreenWheel:
		m.wheelModel, cmd = m.wheelModel.Update(msg)
	case ScreenGenerator:
		m.generatorModel, cmd = m.generatorModel.Update(msg)
	case ScreenTheory:
		m.theoryModel, cmd = m.theoryModel.Update(msg)
	case ScreenChecker:
		m.checkerModel, cmd = m.checkerModel.Update(msg)
	case ScreenManager:
		m.managerModel, cmd = m.managerModel.Update(msg)
	case ScreenSearch:
		m.searchModel, cmd = m.searchModel.Update(msg)
	case ScreenHelp:
		// Help overlay intercepts input in Update before routing.
	}

	return m, cmd
}
